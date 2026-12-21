package editor

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/agentdir"
)

// agentCacheFileName is the agent cache's file name, beside agents.yaml in the per-user config directory.
const agentCacheFileName = "agents-cache.yaml"

// agentCacheMaxAge is how long an agent's entry in agents-cache.yaml is reused before its binary is asked for its version again.
const agentCacheMaxAge = 24 * time.Hour

// maxAgentVersionLabel caps the version shown beside an agent's name.
const maxAgentVersionLabel = 32

var (
	// localAgentCachePath returns where detection keeps agents-cache.yaml; an error leaves the cache unread and unwritten.
	localAgentCachePath = defaultAgentCachePath
	// probeLocalAgent asks one agent binary for its version.
	probeLocalAgent = probeLocalAgentBinary
	// newLocalAgentProbe builds the pass detection runs; tests replace it to point detection at a fake agent and cache.
	newLocalAgentProbe = defaultLocalAgentProbe
)

// probeLocalAgentBinary asks the agent binary at path for its version with the PATH the agent runners start it with (enrichedAgentEnv), so a script CLI such as Codex (#!/usr/bin/env node) finds node when the editor was launched from Finder or the Dock with launchd's minimal PATH.
func probeLocalAgentBinary(ctx context.Context, name, path string) (agentdir.Info, error) {
	return agentdir.ProbeEnv(ctx, name, path, enrichedAgentEnv(os.Environ(), path))
}

// defaultAgentCachePath returns the per-user agents-cache.yaml path, beside agents.yaml (DefaultAgentDefinitionsPath).
func defaultAgentCachePath() (string, error) {
	defs, err := DefaultAgentDefinitionsPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(defs), agentCacheFileName), nil
}

// localAgentProbe is one pass of local agent discovery: the agent table, how a row's binary is found and asked for its version, the cache file (empty for none) and the time the pass runs at.
type localAgentProbe struct {
	defs      []AgentDefinition
	resolve   func(string) (string, bool)
	probe     func(context.Context, string, string) (agentdir.Info, error)
	cachePath string
	now       time.Time
}

// defaultLocalAgentProbe discovers the rows of the person's agent table (the built-in rows when agents.yaml cannot be read) with the editor's binary lookup, keeping the result in the per-user agents-cache.yaml.
func defaultLocalAgentProbe() localAgentProbe {
	defs, err := UserAgentDefinitions()
	if err != nil {
		defs = BuiltinAgentDefinitions()
	}
	cachePath, err := localAgentCachePath()
	if err != nil {
		cachePath = ""
	}
	return localAgentProbe{defs: defs, resolve: resolveLocalAgentBinary, probe: probeLocalAgent, cachePath: cachePath, now: time.Now()}
}

// lookup resolves the table's rows without running any binary, keyed by row ID, and lists the row IDs run would ask for their version. A row reuses its cache entry for the same binary; an entry checked agentCacheMaxAge ago or more still lends its version until run replaces it. It also returns the cache file's bytes (nil when there is none).
func (p localAgentProbe) lookup() (found map[string]agentdir.Info, stale []string, oldData []byte) {
	var cached map[string]agentdir.Info
	if p.cachePath != "" {
		oldData, cached = loadAgentCache(p.cachePath)
	}
	found = make(map[string]agentdir.Info)
	for _, def := range p.defs {
		if _, dup := found[def.ID]; dup || def.ID == "" {
			continue
		}
		path, ok := p.resolve(def.Binary)
		if !ok {
			continue
		}
		c, ok := cached[def.ID]
		if ok && c.Path == path {
			found[def.ID] = c
			if agentCacheFresh(c.Checked, p.now) {
				continue
			}
		} else {
			found[def.ID] = agentdir.Info{Name: def.ID, Path: path, SignIn: agentdir.Unknown}
		}
		stale = append(stale, def.ID)
	}
	return found, stale, oldData
}

// run returns the table's rows whose binary resolves, keyed by row ID. A cache entry for the same row and binary checked less than agentCacheMaxAge ago is reused; every other binary is asked for its version, concurrently, and a binary that fails is kept without one so it is not asked again until its entry ages out. The cache is rewritten when what it holds changes, with mode 0600. It runs binaries, so the editor calls it off the UI thread (Editor.probeLocalAgentVersions).
func (p localAgentProbe) run(ctx context.Context) map[string]agentdir.Info {
	found, stale, oldData := p.lookup()
	checked := p.now.UTC().Truncate(time.Second)
	var mu sync.Mutex
	var wg sync.WaitGroup
	versions := make(map[string]string)
	for _, id := range stale {
		path := found[id].Path
		found[id] = agentdir.Info{Name: id, Path: path, SignIn: agentdir.Unknown, Checked: checked}
		wg.Add(1)
		go func(id, path string) {
			defer wg.Done()
			info, err := p.probe(ctx, id, path)
			if err != nil {
				return
			}
			mu.Lock()
			versions[id] = info.Version
			mu.Unlock()
		}(id, path)
	}
	wg.Wait()
	for id, v := range versions {
		info := found[id]
		info.Version = v
		found[id] = info
	}
	if p.cachePath != "" && (len(found) > 0 || oldData != nil) {
		agents := make([]agentdir.Info, 0, len(found))
		for _, info := range found {
			agents = append(agents, info)
		}
		if data, err := agentdir.EncodeCache(agentdir.Cache{Version: 1, Agents: agents}); err == nil && !bytes.Equal(data, oldData) {
			// The cache only saves probes; a failed write leaves the next pass to probe again.
			_ = writeAgentCache(p.cachePath, data)
		}
	}
	return found
}

// agentCacheFresh reports whether an entry checked at checked may still be reused at now.
func agentCacheFresh(checked, now time.Time) bool {
	age := now.Sub(checked)
	return age >= 0 && age < agentCacheMaxAge
}

// loadAgentCache reads the cache at path, returning its bytes (nil when it does not exist) and its agents by name. A file DecodeCache refuses holds no agents, so the next write replaces it.
func loadAgentCache(path string) ([]byte, map[string]agentdir.Info) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil
	}
	c, err := agentdir.DecodeCache(data)
	if err != nil {
		return data, nil
	}
	out := make(map[string]agentdir.Info, len(c.Agents))
	for _, a := range c.Agents {
		out[a.Name] = a
	}
	return data, out
}

// writeAgentCache replaces the file at path with data through a temporary file beside it, so a reader never sees half a cache, creating its directory with mode 0700 and the file with mode 0600.
func writeAgentCache(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".agents-cache-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return replaceAtomicFile(tmp, path)
}

// agentVersionLabel shortens what an agent's --version printed to its version number: the first word of the first line that starts with a digit, or with v and a digit (so "2.1.0 (Claude Code)" and "codex-cli 0.46.0" give "2.1.0" and "0.46.0"). It returns "" when there is none.
func agentVersionLabel(printed string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(printed), "\n")
	for _, word := range strings.Fields(line) {
		word = strings.TrimRight(word, ",;:)")
		digits := strings.TrimPrefix(word, "v")
		if digits == "" || digits[0] < '0' || digits[0] > '9' {
			continue
		}
		if len(word) > maxAgentVersionLabel {
			word = strings.ToValidUTF8(word[:maxAgentVersionLabel], "")
		}
		return word
	}
	return ""
}
