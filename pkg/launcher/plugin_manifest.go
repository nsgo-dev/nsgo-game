package launcher

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// PluginManifestVersion is the schema version of launcher-plugin.yaml.
const PluginManifestVersion = 1

// PluginManifestFileName is the filename of a declarative local launcher plugin manifest.
const PluginManifestFileName = "launcher-plugin.yaml"

// PluginManifestSchemaURL is the published JSON Schema URL for version 1 launcher-plugin.yaml manifests.
const PluginManifestSchemaURL = "https://nsgo.games/schemas/launcher-plugin.v1.json"

// PluginManifest describes a declarative local plugin placed inside the launcher's
// plugins directory. It is strictly validated as versioned plain-text YAML.
type PluginManifest struct {
	// ManifestVersion must equal PluginManifestVersion (1).
	ManifestVersion int `yaml:"manifestVersion"`
	// ID uniquely identifies the plugin (1-64 lowercase ASCII letters, digits, and '-').
	ID string `yaml:"id"`
	// Name is the human-readable display title of the plugin.
	Name string `yaml:"name"`
	// NameEN is the optional English display title, shown instead of Name when the launcher is in English.
	NameEN string `yaml:"nameEN,omitempty"`
	// Description summarizes what the plugin provides.
	Description string `yaml:"description,omitempty"`
	// DescriptionEN is the optional English summary, shown instead of Description when the launcher is in English.
	DescriptionEN string `yaml:"descriptionEN,omitempty"`
	// Version is the semantic version string of the local plugin.
	Version string `yaml:"version,omitempty"`
	// Author names the plugin author or organization.
	Author string `yaml:"author,omitempty"`
	// Module optionally names the backing Go module path.
	Module string `yaml:"module,omitempty"`
	// Homepage is an optional http/https documentation or source URL.
	Homepage string `yaml:"homepage,omitempty"`
	// Engine is an optional minimum NSGo engine constraint string.
	Engine string `yaml:"engine,omitempty"`
	// API is the launcher plugin API version this manifest targets (1).
	API int `yaml:"api"`
	// Permissions lists host capabilities requested by the plugin.
	Permissions []PluginPermission `yaml:"permissions,omitempty"`
	// Commands declares entries added to the launcher command palette.
	Commands []ManifestCommand `yaml:"commands,omitempty"`
	// ProjectActions declares custom actions shown in Project Detail.
	ProjectActions []ManifestProjectAction `yaml:"projectActions,omitempty"`
	// Settings declares typed per-plugin settings persisted in launcher.yaml.
	Settings []ManifestSetting `yaml:"settings,omitempty"`
}

// ManifestCommand declares one command palette entry in launcher-plugin.yaml.
type ManifestCommand struct {
	// ID uniquely identifies the command within the plugin.
	ID string `yaml:"id"`
	// Title is the display label in the command palette.
	Title string `yaml:"title"`
	// TitleEN is the optional English label, shown instead of Title when the launcher is in English.
	TitleEN string `yaml:"titleEN,omitempty"`
	// Subtitle is an optional secondary hint shown on the right.
	Subtitle string `yaml:"subtitle,omitempty"`
	// SubtitleEN is the optional English hint, shown instead of Subtitle when the launcher is in English.
	SubtitleEN string `yaml:"subtitleEN,omitempty"`
	// Action is the built-in launcher action or message template triggered by the command.
	Action string `yaml:"action,omitempty"`
}

// ManifestProjectAction declares one per-project button in launcher-plugin.yaml.
type ManifestProjectAction struct {
	// ID uniquely identifies the action within the plugin.
	ID string `yaml:"id"`
	// Label is the button text shown in Project Detail.
	Label string `yaml:"label"`
	// LabelEN is the optional English button text, shown instead of Label when the launcher is in English.
	LabelEN string `yaml:"labelEN,omitempty"`
	// Command is the informational CLI command logged when triggered.
	Command string `yaml:"command,omitempty"`
}

// ManifestSetting declares one configurable field in launcher-plugin.yaml.
type ManifestSetting struct {
	// Key is the setting key stored under plugins[].settings in launcher.yaml.
	Key string `yaml:"key"`
	// Label is the human-readable label displayed in the Plugins UI.
	Label string `yaml:"label"`
	// LabelEN is the optional English label, shown instead of Label when the launcher is in English.
	LabelEN string `yaml:"labelEN,omitempty"`
	// Description explains what the setting controls.
	Description string `yaml:"description,omitempty"`
	// DescriptionEN is the optional English explanation, shown instead of Description when the launcher is in English.
	DescriptionEN string `yaml:"descriptionEN,omitempty"`
	// Type is "string", "bool", or "select".
	Type PluginSettingType `yaml:"type"`
	// Default is the initial value when no user override exists.
	Default string `yaml:"default,omitempty"`
	// Options lists allowed values when Type is "select".
	Options []string `yaml:"options,omitempty"`
}

// PluginInspection holds metadata extracted when inspecting a local plugin folder.
type PluginInspection struct {
	// Dir is the resolved filesystem path of the plugin directory.
	Dir string
	// Kind is "launcher" (launcher-plugin.yaml) or "gameplugin" (plugin.yaml).
	Kind string
	// ID is the plugin identifier.
	ID string
	// Name is the display name.
	Name string
	// NameEN is the optional English display name.
	NameEN string
	// Description summarizes the plugin.
	Description string
	// DescriptionEN is the optional English summary.
	DescriptionEN string
	// Version is the plugin version or "(local)".
	Version string
	// Author is the author or organization name.
	Author string
	// Module is the optional Go module path.
	Module string
	// Permissions lists requested capabilities.
	Permissions []PluginPermission
	// Manifest is set when Kind is "launcher".
	Manifest *PluginManifest
	// GameManifest is set when Kind is "gameplugin".
	GameManifest *manifest.Manifest
}

// ParsePluginManifest strictly decodes and validates a launcher-plugin.yaml document.
func ParsePluginManifest(data []byte) (*PluginManifest, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, &loaderr.Error{
			Line:    1,
			Column:  1,
			Problem: "launcher: plugin manifest: empty document (missing manifestVersion)",
			Fix:     fmt.Sprintf("add a launcher-plugin.yaml document starting with manifestVersion: %d", PluginManifestVersion),
		}
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("launcher: plugin manifest: parse: %w", err), "", data, "check the YAML syntax in launcher-plugin.yaml")
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return nil, loaderr.Locate(
			loaderr.Errorf("", fmt.Sprintf("write launcher-plugin.yaml as a YAML mapping starting with manifestVersion: %d", PluginManifestVersion), "launcher: plugin manifest: document must be a YAML mapping"),
			"", data, "",
		)
	}
	if err := checkDuplicateKeys(root.Content[0]); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	hasVersion := false
	for i := 0; i+1 < len(root.Content[0].Content); i += 2 {
		if root.Content[0].Content[i].Value == "manifestVersion" {
			hasVersion = true
			break
		}
	}
	if !hasVersion {
		return nil, loaderr.Locate(
			loaderr.Errorf("manifestVersion", fmt.Sprintf("add manifestVersion: %d at the top of launcher-plugin.yaml", PluginManifestVersion), "launcher: plugin manifest: missing required field manifestVersion"),
			"", data, "",
		)
	}

	var m PluginManifest
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("launcher: plugin manifest: decode: %w", err), "", data, "check the YAML field names in launcher-plugin.yaml")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Locate(
				loaderr.Errorf("", "keep a single YAML document in launcher-plugin.yaml and remove any --- separator", "launcher: plugin manifest: unexpected trailing YAML document"),
				"", data, "",
			)
		}
		return nil, loaderr.Locate(fmt.Errorf("launcher: plugin manifest: decode: %w", err), "", data, "remove trailing YAML content")
	}
	if err := ValidatePluginManifest(&m); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &m, nil
}

// ValidatePluginManifest validates m against version 1 of the launcher-plugin.yaml schema.
func ValidatePluginManifest(m *PluginManifest) error {
	if m == nil {
		return loaderr.Errorf("", "pass a non-nil *launcher.PluginManifest", "launcher: plugin manifest: nil document")
	}
	if m.ManifestVersion != PluginManifestVersion {
		return loaderr.Errorf("manifestVersion", fmt.Sprintf("set manifestVersion: %d", PluginManifestVersion), "launcher: plugin manifest: unsupported manifestVersion %d (want %d)", m.ManifestVersion, PluginManifestVersion)
	}
	if err := manifest.ValidateName(m.ID); err != nil {
		return loaderr.Errorf("id", "use 1 to 64 lowercase ASCII letters, digits, and '-', starting with a letter or digit", "launcher: plugin manifest: invalid id %q", m.ID)
	}
	if strings.TrimSpace(m.Name) == "" {
		return loaderr.Errorf("name", "provide a non-empty plugin display name", "launcher: plugin manifest: name is required")
	}
	if m.API != PluginAPIVersion {
		return loaderr.Errorf("api", fmt.Sprintf("set api: %d", PluginAPIVersion), "launcher: plugin manifest: unsupported api %d (want %d)", m.API, PluginAPIVersion)
	}
	seenPerm := map[PluginPermission]bool{}
	for i, perm := range m.Permissions {
		if !perm.Valid() {
			return loaderr.Errorf(fmt.Sprintf("permissions[%d]", i), "use a valid launcher plugin permission", "launcher: plugin manifest: unknown permission %q", perm)
		}
		if seenPerm[perm] {
			return loaderr.Errorf(fmt.Sprintf("permissions[%d]", i), "remove duplicate permission entries", "launcher: plugin manifest: duplicate permission %q", perm)
		}
		seenPerm[perm] = true
	}
	seenCmd := map[string]bool{}
	for i, c := range m.Commands {
		if strings.TrimSpace(c.ID) == "" || strings.TrimSpace(c.Title) == "" {
			return loaderr.Errorf(fmt.Sprintf("commands[%d]", i), "set non-empty id and title on every command", "launcher: plugin manifest: command requires id and title")
		}
		if seenCmd[c.ID] {
			return loaderr.Errorf(fmt.Sprintf("commands[%d].id", i), "give each command a unique id", "launcher: plugin manifest: duplicate command id %q", c.ID)
		}
		seenCmd[c.ID] = true
	}
	seenAct := map[string]bool{}
	for i, a := range m.ProjectActions {
		if strings.TrimSpace(a.ID) == "" || strings.TrimSpace(a.Label) == "" {
			return loaderr.Errorf(fmt.Sprintf("projectActions[%d]", i), "set non-empty id and label on every project action", "launcher: plugin manifest: project action requires id and label")
		}
		if seenAct[a.ID] {
			return loaderr.Errorf(fmt.Sprintf("projectActions[%d].id", i), "give each project action a unique id", "launcher: plugin manifest: duplicate project action id %q", a.ID)
		}
		seenAct[a.ID] = true
	}
	seenSet := map[string]bool{}
	for i, s := range m.Settings {
		if strings.TrimSpace(s.Key) == "" || strings.TrimSpace(s.Label) == "" {
			return loaderr.Errorf(fmt.Sprintf("settings[%d]", i), "set non-empty key and label on every setting", "launcher: plugin manifest: setting requires key and label")
		}
		if seenSet[s.Key] {
			return loaderr.Errorf(fmt.Sprintf("settings[%d].key", i), "give each setting a unique key", "launcher: plugin manifest: duplicate setting key %q", s.Key)
		}
		seenSet[s.Key] = true
		if !s.Type.Valid() {
			return loaderr.Errorf(fmt.Sprintf("settings[%d].type", i), "set type to string, bool, or select", "launcher: plugin manifest: unknown setting type %q", s.Type)
		}
		if s.Type == SettingSelect && len(s.Options) == 0 {
			return loaderr.Errorf(fmt.Sprintf("settings[%d].options", i), "provide at least one option for select settings", "launcher: plugin manifest: select setting %q requires options", s.Key)
		}
	}
	return nil
}

// MarshalPluginManifest encodes m in deterministic canonical YAML form.
func MarshalPluginManifest(m *PluginManifest) ([]byte, error) {
	if err := ValidatePluginManifest(m); err != nil {
		return nil, err
	}
	out := *m
	out.ManifestVersion = PluginManifestVersion
	if len(m.Permissions) > 0 {
		out.Permissions = slices.Clone(m.Permissions)
	}
	if len(m.Commands) > 0 {
		out.Commands = slices.Clone(m.Commands)
	}
	if len(m.ProjectActions) > 0 {
		out.ProjectActions = slices.Clone(m.ProjectActions)
	}
	if len(m.Settings) > 0 {
		out.Settings = make([]ManifestSetting, len(m.Settings))
		for i, s := range m.Settings {
			sc := s
			if len(s.Options) > 0 {
				sc.Options = slices.Clone(s.Options)
			}
			out.Settings[i] = sc
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&out); err != nil {
		return nil, fmt.Errorf("launcher: plugin manifest: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("launcher: plugin manifest: encode close: %w", err)
	}
	return buf.Bytes(), nil
}

// LoadPluginManifest reads and strictly validates a launcher-plugin.yaml file from disk.
func LoadPluginManifest(path string) (*PluginManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m, err := ParsePluginManifest(data)
	if err != nil {
		return nil, loaderr.WithFile(err, path)
	}
	return m, nil
}

// InspectPluginDir inspects a local directory for launcher-plugin.yaml or a Go
// game plugin's plugin.yaml manifest.
func InspectPluginDir(dir string) (*PluginInspection, error) {
	expanded := expandHome(strings.TrimSpace(dir))
	if expanded == "" {
		return nil, fmt.Errorf("launcher: plugin directory is empty")
	}
	info, err := os.Stat(expanded)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("launcher: %s is not a directory", expanded)
	}

	launcherPath := filepath.Join(expanded, PluginManifestFileName)
	if _, err := os.Stat(launcherPath); err == nil {
		m, err := LoadPluginManifest(launcherPath)
		if err != nil {
			return nil, err
		}
		ver := m.Version
		if ver == "" {
			ver = "0.1.0"
		}
		return &PluginInspection{
			Dir:           expanded,
			Kind:          "launcher",
			ID:            m.ID,
			Name:          m.Name,
			NameEN:        m.NameEN,
			Description:   m.Description,
			DescriptionEN: m.DescriptionEN,
			Version:       ver,
			Author:        m.Author,
			Module:        m.Module,
			Permissions:   slices.Clone(m.Permissions),
			Manifest:      m,
		}, nil
	}

	gamePath := filepath.Join(expanded, manifest.FileName)
	if data, err := os.ReadFile(gamePath); err == nil {
		gm, err := manifest.Parse(data)
		if err != nil {
			return nil, loaderr.WithFile(err, gamePath)
		}
		author := ""
		if len(gm.Authors) > 0 {
			author = strings.Join(gm.Authors, ", ")
		}
		return &PluginInspection{
			Dir:          expanded,
			Kind:         "gameplugin",
			ID:           gm.Name,
			Name:         gm.Name,
			Description:  gm.Description,
			Version:      "(local)",
			Author:       author,
			Module:       gm.Module,
			Permissions:  []PluginPermission{PermProjectsRead, PermUICommands},
			GameManifest: &gm,
		}, nil
	}

	return nil, fmt.Errorf("launcher: %s does not contain %s or %s", expanded, PluginManifestFileName, manifest.FileName)
}
