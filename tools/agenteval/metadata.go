package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	gamemcp "github.com/nsgo-dev/nsgo-game/pkg/mcp"
)

type runMetadata struct {
	Timestamp    string
	CommitSHA    string
	ContextHash  string
	MCPTools     map[string][]string
	MCPToolsHash string
	AgentVersion string
}

func collectRunMetadata(ctx context.Context, opts RunOptions, tasks []*Task, getenv func(string) string, secrets []string) runMetadata {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	meta := runMetadata{
		Timestamp:   nowFn().UTC().Format(time.RFC3339),
		CommitSHA:   gitCommitSHA(opts.RepoRoot),
		ContextHash: computeContextHash(opts.RepoRoot, tasks),
	}

	if opts.MCPTools != nil {
		meta.MCPTools = normalizeMCPTools(opts.MCPTools)
	} else {
		meta.MCPTools = collectMCPTools()
	}
	meta.MCPToolsHash = hashMCPTools(meta.MCPTools)
	meta.AgentVersion = resolveAgentVersion(ctx, opts, getenv, secrets)
	return meta
}

func gitCommitSHA(root string) string {
	if strings.TrimSpace(root) == "" {
		return ""
	}
	out, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// computeContextHash computes a deterministic SHA-256 hex digest over the staged context docs for tasks and the repository's Agent Skill directory.
func computeContextHash(repoRoot string, tasks []*Task) string {
	if strings.TrimSpace(repoRoot) == "" {
		return ""
	}
	absRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		return ""
	}

	relSet := map[string]bool{}
	for _, task := range tasks {
		if task == nil {
			continue
		}
		for _, doc := range task.ContextDocs {
			if err := validateRelPath(doc); err == nil {
				relSet[filepath.ToSlash(filepath.Clean(doc))] = true
			}
		}
	}

	skillRoot, err := safeJoin(absRoot, defaultSkillRelDir)
	if err == nil {
		_ = filepath.WalkDir(skillRoot, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			rel, relErr := filepath.Rel(absRoot, p)
			if relErr == nil {
				relSet[filepath.ToSlash(rel)] = true
			}
			return nil
		})
	}

	if len(relSet) == 0 {
		return ""
	}

	paths := make([]string, 0, len(relSet))
	for rel := range relSet {
		paths = append(paths, rel)
	}
	slices.Sort(paths)

	h := sha256.New()
	hashed := 0
	for _, rel := range paths {
		target, err := safeJoin(absRoot, rel)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(target)
		if err != nil {
			continue
		}
		fmt.Fprintf(h, "%s\x00%d\x00", rel, len(data))
		h.Write(data)
		h.Write([]byte{0})
		hashed++
	}
	if hashed == 0 {
		return ""
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// collectMCPTools returns the sorted tool names exposed by the runtime game MCP bridge and the editor MCP server.
func collectMCPTools() map[string][]string {
	out := map[string][]string{}

	bridge := gamemcp.New(gamemcp.Config{})
	runtimeTools := bridge.Tools()
	if len(runtimeTools) > 0 {
		names := make([]string, 0, len(runtimeTools))
		for _, tool := range runtimeTools {
			if tool.Name != "" {
				names = append(names, tool.Name)
			}
		}
		slices.Sort(names)
		out[editor.DefaultRunningGameMCPServerName] = slices.Compact(names)
	}

	if ed, err := editor.New(nil, nil); err == nil {
		srv := editormcp.New(ed, editormcp.Options{})
		editorTools := srv.Tools()
		_ = srv.Close()
		_ = ed.Close()
		if len(editorTools) > 0 {
			names := make([]string, 0, len(editorTools))
			for _, tool := range editorTools {
				if tool.Name != "" {
					names = append(names, tool.Name)
				}
			}
			slices.Sort(names)
			out[editormcp.ServerName] = slices.Compact(names)
		}
	}

	return out
}

func normalizeMCPTools(in map[string][]string) map[string][]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string][]string, len(in))
	for server, tools := range in {
		server = strings.TrimSpace(server)
		if server == "" {
			continue
		}
		cp := make([]string, 0, len(tools))
		for _, name := range tools {
			name = strings.TrimSpace(name)
			if name != "" {
				cp = append(cp, name)
			}
		}
		slices.Sort(cp)
		out[server] = slices.Compact(cp)
	}
	return out
}

// hashMCPTools returns a deterministic SHA-256 hex digest over sorted MCP server names and their sorted tool lists.
func hashMCPTools(tools map[string][]string) string {
	if len(tools) == 0 {
		return ""
	}
	servers := make([]string, 0, len(tools))
	for name := range tools {
		servers = append(servers, name)
	}
	slices.Sort(servers)

	h := sha256.New()
	for _, server := range servers {
		names := append([]string(nil), tools[server]...)
		slices.Sort(names)
		names = slices.Compact(names)
		fmt.Fprintf(h, "%s\x00", server)
		for _, name := range names {
			fmt.Fprintf(h, "%s\x00", name)
		}
		h.Write([]byte{'\n'})
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func resolveAgentVersion(ctx context.Context, opts RunOptions, getenv func(string) string, secrets []string) string {
	if v := strings.TrimSpace(opts.AgentVersion); v != "" {
		return scrubSecrets(v, secrets)
	}
	if getenv != nil {
		if v := strings.TrimSpace(getenv("AGENT_EVAL_AGENT_VERSION")); v != "" {
			return scrubSecrets(v, secrets)
		}
	}
	switch opts.Mode {
	case ModeAgent, ModeEditor:
		return "builtin/" + runtime.Version()
	case ModeCommand:
		return detectCommandVersion(ctx, opts.AgentCmd, secrets)
	default:
		return ""
	}
}

var skipVersionProbeCommands = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "env": true, "test": true, "[": true,
	"cp": true, "mv": true, "rm": true, "mkdir": true, "touch": true, "echo": true,
	"printf": true, "cat": true, "sleep": true, "true": true, "false": true, "exit": true,
}

func detectCommandVersion(ctx context.Context, agentCmd string, secrets []string) string {
	fields := strings.Fields(agentCmd)
	if len(fields) == 0 {
		return ""
	}
	bin := strings.Trim(fields[0], `"'`)
	if bin == "" || strings.ContainsAny(bin, ";|&$`()<>=") {
		return ""
	}
	base := filepath.Base(bin)
	if skipVersionProbeCommands[base] {
		return ""
	}
	resolved, err := exec.LookPath(bin)
	if err != nil {
		return ""
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(probeCtx, resolved, "--version").CombinedOutput()
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			line = scrubSecrets(line, secrets)
			if len(line) > 120 {
				line = line[:120]
			}
			return line
		}
	}
	return ""
}
