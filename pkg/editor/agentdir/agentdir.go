// Package agentdir is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package agentdir discovers local coding-agent binaries without sending prompts.
package agentdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// SignInState is whether a probed agent's command-line tool is signed in to its provider.
type SignInState string

const (
	// SignedIn is an agent whose own protocol answered as signed in.
	SignedIn SignInState = "signed_in"
	// SignedOut is an agent whose own protocol answered with an authentication error.
	SignedOut SignInState = "signed_out"
	// Unknown is an agent no probe has asked about signing in yet.
	Unknown SignInState = "unknown"
)

// valid reports whether s is one of the three states the cache may hold.
func (s SignInState) valid() bool {
	return s == SignedIn || s == SignedOut || s == Unknown
}

// Model is one model an agent offers: its ID, the label to show and the reasoning-effort levels it accepts.
type Model struct {
	ID     string   `yaml:"id"`
	Label  string   `yaml:"label,omitempty"`
	Effort []string `yaml:"effort,omitempty"`
}

// Info describes one agent binary found on this machine: its name, path and version, whether it is signed in, the models it offers and when it was last checked.
type Info struct {
	Name    string      `yaml:"name"`
	Path    string      `yaml:"path"`
	Version string      `yaml:"version,omitempty"`
	SignIn  SignInState `yaml:"signIn"`
	Models  []Model     `yaml:"models,omitempty"`
	Checked time.Time   `yaml:"checked"`
}

// isSafeModelID matches ^[A-Za-z0-9._:/@+][A-Za-z0-9._:/@+-]{0,127}$ without compiling a 128-state regexp NFA at init. A leading '-' is refused because an agent would read the value as another flag.
func isSafeModelID(v string) bool {
	if len(v) == 0 || len(v) > 128 || v[0] == '-' {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == ':' || c == '/' || c == '@' || c == '+' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// ValidateModelID reports an error unless v is a model ID safe to pass to an agent's command line: 1 to 128 letters, digits and the characters . _ : / @ + -, not starting with -. It is the one rule the editor's agent runners check a model ID and a reasoning-effort level against.
func ValidateModelID(v string) error {
	if !isSafeModelID(v) {
		return fmt.Errorf("agentdir: invalid model id %q", v)
	}
	return nil
}

// Probe runs the binary at path with --version, waiting at most three seconds, and describes it under name with the version it printed and the time it was checked (UTC, whole seconds). It never sends a prompt. A version answer says nothing about signing in, so the sign-in state is always Unknown. A binary that fails returns an Info with an unknown sign-in state and the error.
func Probe(ctx context.Context, name, path string) (Info, error) {
	return ProbeEnv(ctx, name, path, nil)
}

// ProbeEnv is Probe with the binary run in env, in the form os.Environ returns; a nil env runs it in the calling process's environment. A caller started from a desktop launcher passes an environment whose PATH reaches the interpreter a script agent such as a Node CLI starts with.
func ProbeEnv(ctx context.Context, name, path string, env []string) (Info, error) {
	if path == "" {
		return Info{}, errors.New("agentdir: empty binary path")
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, "--version")
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return Info{Name: name, Path: path, SignIn: Unknown}, err
	}
	return Info{Name: name, Path: path, Version: strings.TrimSpace(string(out)), SignIn: Unknown, Checked: time.Now().UTC().Truncate(time.Second)}, nil
}

// Cache is the editor's saved list of discovered agents, a YAML file whose version is 1.
type Cache struct {
	Version int    `yaml:"version"`
	Agents  []Info `yaml:"agents,omitempty"`
}

// EncodeCache writes c as YAML with two-space indentation, setting a zero Version to 1 and listing the agents sorted by name, so the same agents always encode to the same bytes. It refuses a cache DecodeCache would refuse.
func EncodeCache(c Cache) ([]byte, error) {
	if c.Version == 0 {
		c.Version = 1
	}
	if err := validateCache(c); err != nil {
		return nil, err
	}
	c.Agents = slices.Clone(c.Agents)
	slices.SortStableFunc(c.Agents, func(a, b Info) int { return strings.Compare(a.Name, b.Name) })
	var b bytes.Buffer
	e := yaml.NewEncoder(&b)
	e.SetIndent(2)
	if err := e.Encode(c); err != nil {
		return nil, err
	}
	return b.Bytes(), e.Close()
}

// fixCache is the fix a cache load error gets when no more specific one applies.
const fixCache = "write the agent cache as version: 1 YAML with an agents list, or delete it so the editor probes the agents again"

// DecodeCache reads a cache from YAML, refusing unknown fields, a second document, any version but 1, a sign-in state other than signed_in, signed_out or unknown, and a model ID or effort level ValidateModelID refuses, so a value read back from the file is safe to pass to an agent's command line. Its errors are *loaderr.Error values with the line and field at fault.
func DecodeCache(data []byte) (Cache, error) {
	c, err := decodeCache(data)
	if err != nil {
		return Cache{}, loaderr.Locate(err, "", data, fixCache)
	}
	return c, nil
}

func decodeCache(data []byte) (Cache, error) {
	var c Cache
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(&c); err != nil {
		if errors.Is(err, io.EOF) {
			return Cache{}, loaderr.Errorf("", fixCache, "agentdir: empty cache")
		}
		return Cache{}, err
	}
	var extra yaml.Node
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return Cache{}, err
		}
		return Cache{}, &loaderr.Error{Line: extra.Line, Column: extra.Column, Problem: "agentdir: unexpected second YAML document", Fix: "keep one YAML document in the agent cache"}
	}
	if err := validateCache(c); err != nil {
		return Cache{}, err
	}
	return c, nil
}

// validateCache refuses a cache whose version, sign-in states, model IDs or effort levels the format does not allow.
func validateCache(c Cache) error {
	if c.Version != 1 {
		return loaderr.Errorf("version", "set version: 1", "agentdir: unsupported cache version %d", c.Version)
	}
	for _, a := range c.Agents {
		if !a.SignIn.valid() {
			return loaderr.Errorf("signIn", "use signed_in, signed_out or unknown", "agentdir: agent %q has unknown sign-in state %q", a.Name, a.SignIn)
		}
		for _, m := range a.Models {
			if err := ValidateModelID(m.ID); err != nil {
				return loaderr.Errorf("id", fixModelID, "agentdir: agent %q: invalid model id %q", a.Name, m.ID)
			}
			for _, effort := range m.Effort {
				if err := ValidateModelID(effort); err != nil {
					return loaderr.Errorf("effort", fixModelID, "agentdir: agent %q model %q: invalid effort level %q", a.Name, m.ID, effort)
				}
			}
		}
	}
	return nil
}

// fixModelID is the fix a refused model ID or effort level gets.
const fixModelID = "use 1 to 128 letters, digits and . _ : / @ + -, not starting with -, or delete the cache so the editor probes the agents again"
