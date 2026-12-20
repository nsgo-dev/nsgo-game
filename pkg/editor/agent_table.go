package editor

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/atomicfile"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// AgentAdapter identifies the protocol a local agent speaks.
type AgentAdapter string

const (
	// AgentAdapterACP runs the agent with ACPAgentRunner over the Agent Client Protocol.
	AgentAdapterACP AgentAdapter = "acp"
	// AgentAdapterClaude runs the agent with CLIAgentRunner's Claude Code adapter and launch policy.
	AgentAdapterClaude AgentAdapter = "claude"
	// AgentAdapterCodex runs the agent with CLIAgentRunner's Codex adapter and launch policy.
	AgentAdapterCodex AgentAdapter = "codex"
)

// AgentDefinition is one row of the agent table: a local agent executable and how the composer runs it. Rows are user-level configuration (the built-in rows and the person's agents.yaml) and are never read from a project directory.
type AgentDefinition struct {
	// ID names the row; AgentRequest.AgentKind holds it (for example "claude" or "gemini").
	ID string `yaml:"id"`
	// Label is the agent's display name.
	Label string `yaml:"label"`
	// Binary is the executable, a name looked up like the claude and codex CLIs or an absolute path.
	Binary string `yaml:"bin"`
	// Aliases are other names the agent goes by, matched with ID against a connected MCP client's name.
	Aliases []string `yaml:"aliases,omitempty"`
	// Adapter is the protocol the agent speaks.
	Adapter AgentAdapter `yaml:"adapter"`
	// ACPArgs are the arguments that start the agent as an ACP server on stdio; required for the acp adapter.
	ACPArgs []string `yaml:"acp_args,omitempty"`
	// ACPFallbacks are argument sets tried in order when the agent fails before its prompt is sent, such as the flag an older release used.
	ACPFallbacks [][]string `yaml:"acp_fallbacks,omitempty"`
	// LoginArgs are the arguments that sign the person in, run in a terminal.
	LoginArgs []string `yaml:"login_args,omitempty"`
	// ModelFlag, when set, is the command-line flag that picks the model at launch (for example "--model"); without it an ACP agent's model is set through the session's model config option.
	ModelFlag string `yaml:"model_flag,omitempty"`
	// ExplicitOnly keeps the composer from choosing the row on its own: it runs only when a request names it (AgentRequest.AgentKind, as the connected MCP client's name or a route sets it), never as the first installed agent. The built-in opencode row sets it, because OpenCode's default permissions let it edit files and run commands without asking and it loads the project's own OpenCode configuration, so the editor's answers to its permission requests cannot hold it to the local agent launch policy.
	ExplicitOnly bool `yaml:"explicit_only,omitempty"`
}

// AgentDefinitionsFile is the agents.yaml document.
type AgentDefinitionsFile struct {
	// Version is the format version, AgentDefinitionsVersion.
	Version int `yaml:"version"`
	// Agents are the rows, in the order the composer tries them when no agent is chosen (skipping ExplicitOnly rows).
	Agents []AgentDefinition `yaml:"agents"`
}

// AgentDefinitionsVersion is the version of the agents.yaml format this package reads and writes.
const AgentDefinitionsVersion = 1

const (
	fixAgentDefinitionsDoc = "write agents.yaml as version: 1 with an agents list of rows with id, label, bin and adapter"
	maxAgentDefinitionsLen = 1 << 20
)

// BuiltinAgentDefinitions lists the native adapters and the ACP agents the composer knows without an agents.yaml. Each ACP row's arguments are the ones the agent's own documentation gives: `gemini --acp` (`--experimental-acp` before Gemini CLI renamed it), `opencode acp`, and `kimi acp` (`kimi --acp` before Kimi Code CLI made it a subcommand). The opencode row is ExplicitOnly.
func BuiltinAgentDefinitions() []AgentDefinition {
	return []AgentDefinition{
		{ID: "claude", Label: "Claude Code", Binary: "claude", Adapter: AgentAdapterClaude},
		{ID: "codex", Label: "Codex", Binary: "codex", Adapter: AgentAdapterCodex},
		{ID: "gemini", Label: "Gemini CLI", Binary: "gemini", Adapter: AgentAdapterACP, ACPArgs: []string{"--acp"}, ACPFallbacks: [][]string{{"--experimental-acp"}}},
		{ID: "opencode", Label: "OpenCode", Binary: "opencode", Adapter: AgentAdapterACP, ACPArgs: []string{"acp"}, LoginArgs: []string{"auth", "login"}, ExplicitOnly: true},
		{ID: "kimi", Label: "Kimi Code", Binary: "kimi", Adapter: AgentAdapterACP, ACPArgs: []string{"acp"}, ACPFallbacks: [][]string{{"--acp"}}, LoginArgs: []string{"login"}},
	}
}

// DefaultAgentDefinitionsPath returns the per-user agents.yaml path, beside editor.yaml under the user config directory (for example "$UserConfigDir/nsgo-game/agents.yaml").
func DefaultAgentDefinitionsPath() (string, error) {
	settings, err := DefaultSettingsPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(settings), "agents.yaml"), nil
}

// LoadAgentDefinitions reads the agents.yaml file at path.
func LoadAgentDefinitions(path string) ([]AgentDefinition, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	f, err := ParseAgentDefinitions(data)
	if err != nil {
		return nil, loaderr.WithFile(err, path)
	}
	return f.Agents, nil
}

// SaveAgentDefinitions writes agents to path as an agents.yaml file in its canonical form, keeping the rows' order.
func SaveAgentDefinitions(path string, agents []AgentDefinition) error {
	data, err := EncodeAgentDefinitions(&AgentDefinitionsFile{Version: AgentDefinitionsVersion, Agents: agents})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(path, data, 0o600)
}

// ParseAgentDefinitions decodes an agents.yaml document. It refuses unknown fields, a missing or unsupported version, a second document and invalid rows, with a *loaderr.Error that names the field.
func ParseAgentDefinitions(data []byte) (*AgentDefinitionsFile, error) {
	f, err := parseAgentDefinitions(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixAgentDefinitionsDoc)
	}
	return f, nil
}

func parseAgentDefinitions(data []byte) (*AgentDefinitionsFile, error) {
	if len(data) > maxAgentDefinitionsLen {
		return nil, fmt.Errorf("editor: agent definitions exceed %d bytes", maxAgentDefinitionsLen)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var f AgentDefinitionsFile
	if err := dec.Decode(&f); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("editor: empty agent definitions document")
		}
		return nil, fmt.Errorf("editor: decode agent definitions: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, loaderr.Errorf("", "keep a single YAML document in agents.yaml and remove any --- separator", "editor: unexpected trailing YAML document in agent definitions")
		}
		return nil, fmt.Errorf("editor: decode agent definitions: %w", err)
	}
	if err := validateAgentDefinitionsFile(&f); err != nil {
		return nil, err
	}
	return &f, nil
}

// EncodeAgentDefinitions validates f and returns its canonical YAML: the fields in a fixed order and the rows in f's order, which is the order the composer tries them.
func EncodeAgentDefinitions(f *AgentDefinitionsFile) ([]byte, error) {
	if f == nil {
		return nil, errors.New("editor: nil agent definitions")
	}
	if err := validateAgentDefinitionsFile(f); err != nil {
		return nil, err
	}
	out := *f
	if out.Agents == nil {
		out.Agents = []AgentDefinition{}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&out); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("editor: encode agent definitions: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("editor: encode agent definitions: %w", err)
	}
	return buf.Bytes(), nil
}

func validateAgentDefinitionsFile(f *AgentDefinitionsFile) error {
	if f.Version != AgentDefinitionsVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", AgentDefinitionsVersion), "editor: unsupported agent definitions version %d (want %d)", f.Version, AgentDefinitionsVersion)
	}
	return validateAgentDefinitions(f.Agents)
}

func validateAgentDefinitions(agents []AgentDefinition) error {
	seen := map[string]bool{}
	for i, agent := range agents {
		field := func(name string) string { return fmt.Sprintf("agents[%d].%s", i, name) }
		if !validAgentDefinitionID(agent.ID) {
			return loaderr.Errorf(field("id"), "use lowercase letters, digits, '-' and '_'", "editor: agent id %q is not valid", agent.ID)
		}
		if seen[agent.ID] {
			return loaderr.Errorf(field("id"), "give each row its own id", "editor: duplicate agent id %q", agent.ID)
		}
		seen[agent.ID] = true
		if strings.TrimSpace(agent.Label) == "" {
			return loaderr.Errorf(field("label"), "set the agent's display name", "editor: agent %q has no label", agent.ID)
		}
		if strings.TrimSpace(agent.Binary) == "" || strings.HasPrefix(agent.Binary, "-") {
			return loaderr.Errorf(field("bin"), "set bin to the agent's executable name or absolute path", "editor: agent %q has no valid bin", agent.ID)
		}
		switch agent.Adapter {
		case AgentAdapterACP:
			if len(agent.ACPArgs) == 0 {
				return loaderr.Errorf(field("acp_args"), "set the arguments that start the agent as an ACP server, such as [acp] or [--acp]", "editor: ACP agent %q has no acp_args", agent.ID)
			}
			for j, args := range agent.ACPFallbacks {
				if len(args) == 0 {
					return loaderr.Errorf(fmt.Sprintf("agents[%d].acp_fallbacks[%d]", i, j), "remove the empty argument set", "editor: agent %q has an empty fallback", agent.ID)
				}
			}
		case AgentAdapterClaude, AgentAdapterCodex:
			if len(agent.ACPArgs) > 0 || len(agent.ACPFallbacks) > 0 {
				return loaderr.Errorf(field("adapter"), "use adapter: acp, or remove acp_args and acp_fallbacks", "editor: agent %q has ACP arguments but adapter %q", agent.ID, agent.Adapter)
			}
		default:
			return loaderr.Errorf(field("adapter"), "set adapter to acp, claude or codex", "editor: agent %q has unknown adapter %q", agent.ID, agent.Adapter)
		}
		if agent.ModelFlag != "" && (!strings.HasPrefix(agent.ModelFlag, "-") || strings.ContainsAny(agent.ModelFlag, " \t\r\n=")) {
			return loaderr.Errorf(field("model_flag"), "set model_flag to one flag, such as --model", "editor: agent %q has an invalid model_flag %q", agent.ID, agent.ModelFlag)
		}
	}
	return nil
}

func validAgentDefinitionID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// MergeAgentDefinitions returns the agent table the composer uses: the person's rows first, in their order, then the built-in rows whose IDs they do not use.
func MergeAgentDefinitions(user []AgentDefinition) []AgentDefinition {
	out := make([]AgentDefinition, 0, len(user)+5)
	seen := map[string]bool{}
	for _, def := range user {
		seen[def.ID] = true
		out = append(out, def)
	}
	for _, def := range BuiltinAgentDefinitions() {
		if !seen[def.ID] {
			out = append(out, def)
		}
	}
	return out
}

// UserAgentDefinitions returns the agent table from the person's agents.yaml at DefaultAgentDefinitionsPath merged with the built-in rows, or the built-in rows alone when there is no such file. It never reads a project's files.
func UserAgentDefinitions() ([]AgentDefinition, error) {
	path, err := DefaultAgentDefinitionsPath()
	if err != nil {
		return BuiltinAgentDefinitions(), nil
	}
	user, err := LoadAgentDefinitions(path)
	if errors.Is(err, fs.ErrNotExist) {
		return BuiltinAgentDefinitions(), nil
	}
	if err != nil {
		return nil, err
	}
	return MergeAgentDefinitions(user), nil
}

// findAgentDefinition returns the row of defs whose ID is id.
func findAgentDefinition(defs []AgentDefinition, id string) (AgentDefinition, bool) {
	for _, def := range defs {
		if def.ID == id {
			return def, true
		}
	}
	return AgentDefinition{}, false
}
