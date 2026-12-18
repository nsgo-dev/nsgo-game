package repocheck_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
)

// pluginMCPServer is one stdio MCP server as the plugin manifests and `.mcp.json` declare it.
type pluginMCPServer struct {
	Type    string   `json:"type,omitempty"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

// readPluginJSON decodes the JSON file at rel, refusing fields v does not declare so a misspelled key fails the test.
func readPluginJSON(t *testing.T, rel string, v any) {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("decode %s: %v", rel, err)
	}
}

// requirePluginPath fails the test unless p is a "./"-relative path from the repository root, which is both plugins' root, naming a file or directory that exists inside it.
func requirePluginPath(t *testing.T, manifest, p string) {
	t.Helper()
	if !strings.HasPrefix(p, "./") || strings.Contains(p, "..") {
		t.Errorf("%s: path %q must start with ./ and stay inside the repository", manifest, p)
		return
	}
	if _, err := os.Stat(filepath.FromSlash(p)); err != nil {
		t.Errorf("%s: path %q: %v", manifest, p, err)
	}
}

// TestAgentPluginManifests verifies that the Claude Code and Codex plugin manifests and their marketplaces name paths that exist, that both plugins bundle every skill under skills/ and the same two MCP servers, and that those servers are the ones `go tool game mcp install` and the editor's default settings configure (#1947).
func TestAgentPluginManifests(t *testing.T) {
	var claude struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Author      struct {
			Name string `json:"name"`
		} `json:"author"`
		Homepage   string                     `json:"homepage"`
		Repository string                     `json:"repository"`
		License    string                     `json:"license"`
		MCPServers map[string]pluginMCPServer `json:"mcpServers"`
	}
	readPluginJSON(t, ".claude-plugin/plugin.json", &claude)

	var claudeMarket struct {
		Name  string `json:"name"`
		Owner struct {
			Name string `json:"name"`
		} `json:"owner"`
		Plugins []struct {
			Name        string `json:"name"`
			Source      string `json:"source"`
			Description string `json:"description"`
		} `json:"plugins"`
	}
	readPluginJSON(t, ".claude-plugin/marketplace.json", &claudeMarket)

	var codex struct {
		Name                  string   `json:"name"`
		Description           string   `json:"description"`
		Skills                []string `json:"skills"`
		MCPServers            string   `json:"mcpServers"`
		RequiresLocalExecutor bool     `json:"requires_local_executor"`
		Extensions            struct {
			OpenAI struct {
				OnboardingSkill string `json:"onboardingSkill"`
			} `json:"com.openai"`
		} `json:"extensions"`
		Interface struct {
			DisplayName      string `json:"displayName"`
			ShortDescription string `json:"shortDescription"`
		} `json:"interface"`
	}
	readPluginJSON(t, ".codex-plugin/plugin.json", &codex)

	var codexMarket struct {
		Name      string `json:"name"`
		Interface struct {
			DisplayName string `json:"displayName"`
		} `json:"interface"`
		Plugins []struct {
			Name   string `json:"name"`
			Source struct {
				Source string `json:"source"`
				Path   string `json:"path"`
			} `json:"source"`
			Policy struct {
				Installation   string `json:"installation"`
				Authentication string `json:"authentication"`
			} `json:"policy"`
			Category string `json:"category"`
		} `json:"plugins"`
	}
	readPluginJSON(t, ".agents/plugins/marketplace.json", &codexMarket)

	const pluginName = "nsgo-game"
	if claude.Name != pluginName || codex.Name != pluginName {
		t.Errorf("plugin names = %q (Claude Code), %q (Codex), want %q", claude.Name, codex.Name, pluginName)
	}
	if claude.Description == "" || codex.Description == "" || codex.Interface.DisplayName == "" {
		t.Error("both plugin manifests need a description, and the Codex one an interface.displayName")
	}
	if len(claudeMarket.Plugins) != 1 || claudeMarket.Plugins[0].Name != pluginName || claudeMarket.Plugins[0].Source != "./" || claudeMarket.Owner.Name == "" {
		t.Errorf(".claude-plugin/marketplace.json must list only %q with source ./ and name an owner: %+v", pluginName, claudeMarket)
	}
	if len(codexMarket.Plugins) != 1 || codexMarket.Plugins[0].Name != pluginName || codexMarket.Plugins[0].Source.Source != "local" || codexMarket.Plugins[0].Source.Path != "./" {
		t.Errorf(".agents/plugins/marketplace.json must list only %q from the local path ./: %+v", pluginName, codexMarket)
	}

	// Claude Code loads every skill under the plugin root's skills/ directory; Codex loads the directories its manifest lists.
	if !slices.Equal(codex.Skills, []string{"./skills/"}) {
		t.Errorf(".codex-plugin/plugin.json skills = %q, want [./skills/], the directory Claude Code reads", codex.Skills)
	}
	for _, p := range codex.Skills {
		requirePluginPath(t, ".codex-plugin/plugin.json", p)
	}
	onboarding := codex.Extensions.OpenAI.OnboardingSkill
	requirePluginPath(t, ".codex-plugin/plugin.json", onboarding)
	if onboarding != "./skills/nsgo-game-onboarding/SKILL.md" {
		t.Errorf(".codex-plugin/plugin.json onboardingSkill = %q, want ./skills/nsgo-game-onboarding/SKILL.md", onboarding)
	}
	if !codex.RequiresLocalExecutor {
		t.Error(".codex-plugin/plugin.json must set requires_local_executor: both MCP servers run go tool in the project")
	}
	var skills []string
	entries, err := os.ReadDir("skills")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		skillPath := filepath.Join("skills", e.Name(), "SKILL.md")
		raw, err := os.ReadFile(skillPath)
		if err != nil {
			t.Errorf("skills/%s: %v", e.Name(), err)
			continue
		}
		fm, _ := parseSkillFrontmatter(t, raw)
		if fm.Name != e.Name() || !skillNamePattern.MatchString(fm.Name) || len(fm.Name) > 64 {
			t.Errorf("%s: frontmatter name %q must be the directory name %q and a valid Agent Skill name", skillPath, fm.Name, e.Name())
		}
		if d := strings.TrimSpace(fm.Description); d == "" || len(fm.Description) > 1024 {
			t.Errorf("%s: frontmatter description must be non-empty and at most 1024 bytes", skillPath)
		}
		skills = append(skills, e.Name())
	}
	if !slices.Equal(skills, []string{"nsgo-game", "nsgo-game-onboarding"}) {
		t.Errorf("skills/ holds %q, want the skill and the onboarding skill the plugins bundle", skills)
	}

	requirePluginPath(t, ".codex-plugin/plugin.json", codex.MCPServers)
	var codexMCP struct {
		MCPServers map[string]pluginMCPServer `json:"mcpServers"`
	}
	readPluginJSON(t, codex.MCPServers, &codexMCP)

	editorCmd, editorArgs := editor.EditorMCPServerCommand()
	want := map[string]pluginMCPServer{"nsgo-game-editor": {Command: editorCmd, Args: editorArgs}}
	for _, s := range editor.DefaultAgentMCPServers() {
		want[s.Name] = pluginMCPServer{Command: s.Command, Args: s.Args}
	}
	if len(want) != 2 {
		t.Fatalf("expected the editor and the running game as the default servers, got %v", slices.Sorted(maps.Keys(want)))
	}
	stdio := func(m map[string]pluginMCPServer) map[string]pluginMCPServer {
		out := map[string]pluginMCPServer{}
		for name, s := range m {
			if s.Type != "" && s.Type != "stdio" {
				t.Errorf("MCP server %q has type %q, want stdio", name, s.Type)
			}
			s.Type = ""
			out[name] = s
		}
		return out
	}
	equal := func(a, b map[string]pluginMCPServer) bool {
		return maps.EqualFunc(a, b, func(x, y pluginMCPServer) bool { return x.Command == y.Command && slices.Equal(x.Args, y.Args) })
	}
	if got := stdio(claude.MCPServers); !equal(got, want) {
		t.Errorf(".claude-plugin/plugin.json mcpServers = %+v, want %+v", got, want)
	}
	if got := stdio(codexMCP.MCPServers); !equal(got, want) {
		t.Errorf("%s mcpServers = %+v, want %+v", codex.MCPServers, got, want)
	}

	// The plugins' editor server must be the entry `go tool game mcp install` writes, so a project set up either way has one editor server, not two.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte("version: 2\nname: Plugin\nid: dev.example.plugin\nappVersion: 1.0.0\nwindow:\n  width: 320\n  height: 180\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := editormcp.Install(dir); err != nil {
		t.Fatalf("editormcp.Install: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, editormcp.ClaudeConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	var installed struct {
		MCPServers map[string]pluginMCPServer `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &installed); err != nil {
		t.Fatalf("decode installed %s: %v", editormcp.ClaudeConfigFile, err)
	}
	if got, ok := installed.MCPServers["nsgo-game-editor"]; !ok || got.Command != editorCmd || !slices.Equal(got.Args, editorArgs) {
		t.Errorf("go tool game mcp install wrote %+v, want nsgo-game-editor running %s %v as the plugins do", installed.MCPServers, editorCmd, editorArgs)
	}
}
