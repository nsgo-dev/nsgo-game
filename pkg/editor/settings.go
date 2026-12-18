package editor

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

// SettingsVersion is the oldest YAML schema version of per-user editor settings files that this package reads and writes (1).
const SettingsVersion = 1

// SettingsCurrentVersion is the newest YAML schema version of per-user editor settings files (2), adding agent.generators for MCP asset generator servers across images, sound, textures, models, animation, and tiles.
const SettingsCurrentVersion = 2

// SettingsSchemaURL is where the JSON Schema of version 1 editor settings files is published.
// EncodeEditorSettings names it in a yaml-language-server comment on the first line of version 1 files so editors and AI tools validate and complete editor settings files as they are written.
const SettingsSchemaURL = "https://nsgo.games/schemas/editor-settings.v1.json"

// SettingsSchemaComment is the first line EncodeEditorSettings writes for version 1 settings: a YAML comment pointing a YAML language server at SettingsSchemaURL. ParseEditorSettings ignores it like any other comment.
const SettingsSchemaComment = "# yaml-language-server: $schema=" + SettingsSchemaURL

// SettingsSchemaURLV2 is where the JSON Schema of version 2 editor settings files is published.
const SettingsSchemaURLV2 = "https://nsgo.games/schemas/editor-settings.v2.json"

// SettingsSchemaCommentV2 is the first line EncodeEditorSettings writes for version 2 settings, pointing a YAML language server at SettingsSchemaURLV2.
const SettingsSchemaCommentV2 = "# yaml-language-server: $schema=" + SettingsSchemaURLV2

func settingsSchemaComment(version int) string {
	if version == SettingsCurrentVersion {
		return SettingsSchemaCommentV2
	}
	return SettingsSchemaComment
}

// Language selects the editor UI language.
type Language string

const (
	// LanguageSystem follows the operating system's locale (falling back to English when not Simplified Chinese).
	LanguageSystem Language = "system"
	// LanguageEnglish shows the editor UI in English.
	LanguageEnglish Language = "en"
	// LanguageChinese shows the editor UI in Simplified Chinese.
	LanguageChinese Language = "zh"
)

// Valid reports whether l is a recognized editor language choice.
func (l Language) Valid() bool {
	switch l {
	case LanguageSystem, LanguageEnglish, LanguageChinese:
		return true
	default:
		return false
	}
}

// Appearance selects the editor's color scheme.
type Appearance string

const (
	// AppearanceSystem follows the operating system's light or dark appearance.
	AppearanceSystem Appearance = "system"
	// AppearanceLight forces the light appearance regardless of the system setting.
	AppearanceLight Appearance = "light"
	// AppearanceDark forces the dark appearance regardless of the system setting.
	AppearanceDark Appearance = "dark"
)

// Valid reports whether a is a recognized editor appearance choice.
func (a Appearance) Valid() bool {
	switch a {
	case AppearanceSystem, AppearanceLight, AppearanceDark:
		return true
	default:
		return false
	}
}

// CoreAppearance converts a to NSGo's core.Appearance for Scope.SetAppearance.
func (a Appearance) CoreAppearance() core.Appearance {
	switch a {
	case AppearanceLight:
		return core.AppearanceLight
	case AppearanceDark:
		return core.AppearanceDark
	default:
		return core.AppearanceSystem
	}
}

// InterfaceSize scales the editor's typography and controls together.
type InterfaceSize string

const (
	// InterfaceSizeCompact uses a slightly denser 90% scale for text and controls.
	InterfaceSizeCompact InterfaceSize = "compact"
	// InterfaceSizeDefault uses the standard 100% Spec scale.
	InterfaceSizeDefault InterfaceSize = "default"
	// InterfaceSizeLarge uses a roomier 115% scale for text and controls.
	InterfaceSizeLarge InterfaceSize = "large"
)

// Valid reports whether s is a recognized interface size choice.
func (s InterfaceSize) Valid() bool {
	switch s {
	case InterfaceSizeCompact, InterfaceSizeDefault, InterfaceSizeLarge:
		return true
	default:
		return false
	}
}

// Scale returns the multiplier applied to editor typography and control sizes.
func (s InterfaceSize) Scale() float32 {
	switch s {
	case InterfaceSizeCompact:
		return 0.9
	case InterfaceSizeLarge:
		return 1.15
	default:
		return 1.0
	}
}

// Navigation3D selects the 3D viewport's mouse navigation mapping.
type Navigation3D string

const (
	// Navigation3DDefault orbits on left-drag, pans on Shift+left-drag or middle-drag, flies on right-drag, and dollies on the mouse wheel.
	Navigation3DDefault Navigation3D = "default"
	// Navigation3DBlender orbits on middle-drag, pans on Shift+middle-drag, flies on right-drag, dollies on the mouse wheel, and leaves left-drag to selection and gizmos.
	Navigation3DBlender Navigation3D = "blender"
	// Navigation3DMaya orbits on Alt+left-drag, pans on middle-drag (or Alt+middle-drag), dollies on Alt+right-drag or the mouse wheel, flies on plain right-drag, and leaves plain left-drag to selection and gizmos.
	Navigation3DMaya Navigation3D = "maya"
)

// Valid reports whether n is a recognized 3D mouse navigation mapping.
func (n Navigation3D) Valid() bool {
	switch n {
	case Navigation3DDefault, Navigation3DBlender, Navigation3DMaya:
		return true
	default:
		return false
	}
}

// ScriptPluginConsent records the host capabilities the user has granted one script plugin in one project, stored in per-user editor settings rather than game.yaml.
type ScriptPluginConsent struct {
	// Project identifies the project by its cleaned slash-separated directory path (or project ID when opened without a path).
	Project string `yaml:"project" schema:"required,minLength=1"`
	// Plugin is the script plugin's name (its directory name under editor/plugins/).
	Plugin string `yaml:"plugin" schema:"required,minLength=1"`
	// Capabilities lists the sorted host capability names the user consented to for this plugin.
	Capabilities []string `yaml:"capabilities,omitempty,flow"`
}

// EditorSettings holds per-user editor preferences saved outside any game project as versioned YAML.
// A file looks like this:
//
//	# yaml-language-server: $schema=https://nsgo.games/schemas/editor-settings.v1.json
//	version: 1
//	language: system
//	appearance: system
//
// ParseEditorSettings decodes it strictly and EncodeEditorSettings writes it back in canonical form, so a file EncodeEditorSettings wrote survives a load and save byte for byte.
type EditorSettings struct {
	// Version is the schema version, from SettingsVersion (1) to SettingsCurrentVersion (2).
	Version int `yaml:"version" schema:"required"`
	// Language selects the editor UI language ("system", "en", or "zh").
	Language Language `yaml:"language" schema:"required,enum=system|en|zh"`
	// Appearance selects the editor color scheme ("system", "light", or "dark").
	Appearance Appearance `yaml:"appearance" schema:"required,enum=system|light|dark"`
	// AutoSave controls whether kept edits save automatically after 2 seconds.
	// When omitted, autosave is enabled by default.
	AutoSave *bool `yaml:"autoSave,omitempty"`
	// InterfaceSize scales editor text and controls together ("compact", "default", or "large").
	// When omitted, "default" is used.
	InterfaceSize InterfaceSize `yaml:"interfaceSize,omitempty" schema:"enum=compact|default|large"`
	// Snap holds per-user viewport snapping and 2D snap grid preferences (step in px, rotation step in degrees, grid overlay).
	Snap *SnapSettings `yaml:"snap,omitempty"`
	// ShowAgentChanges controls whether viewport outlines highlight agent changes while a review is open.
	// When omitted, outlines are shown by default.
	ShowAgentChanges *bool `yaml:"showAgentChanges,omitempty"`
	// Navigation3D selects the 3D viewport's mouse navigation mapping ("default", "blender", or "maya").
	// When omitted, "default" is used.
	Navigation3D Navigation3D `yaml:"navigation3D,omitempty" schema:"enum=default|blender|maya"`
	// ViewportOverlays lists the enabled 2D viewport overlay IDs in canonical sorted order.
	// When omitted, the editor uses DefaultViewportOverlays(); an empty list disables all overlays.
	ViewportOverlays *[]string `yaml:"viewportOverlays,omitempty"`
	// HiddenOverlayKinds lists Spec overlay legend kinds toggled off by the user
	// ("selection", "agent", "added", "changed", "removed", "problem") in canonical sorted order.
	HiddenOverlayKinds []string `yaml:"hiddenOverlayKinds,omitempty"`
	// OverlayLegend lists the enabled Spec viewport overlay legend kinds
	// ("selection", "agent", "added", "changed", "removed", "problem") in canonical sorted order.
	// When omitted, all six legend kinds are enabled by default; an empty list hides all six kinds.
	OverlayLegend *[]string `yaml:"overlayLegend,omitempty"`
	// Shortcuts overrides default command shortcuts keyed by command ID (for example "view.frame": "g"). An empty string explicitly unbinds a command.
	Shortcuts map[string]string `yaml:"shortcuts,omitempty"`
	// SeenTips lists the onboarding tip IDs already seen or skipped by this user in canonical sorted order.
	// Help › Replay tips clears the first-run review tip IDs so each tip shows again.
	SeenTips []string `yaml:"seenTips,omitempty"`
	// Agent stores per-computer preferences for connected models, MCP tools, external MCP servers, weekly usage limit, and outbound privacy rules. Secrets such as API keys are never stored here.
	Agent *AgentSettings `yaml:"agent,omitempty"`
	// ScriptPluginConsent records per-computer user consent for script plugins' requested capabilities, sorted by project and plugin name.
	ScriptPluginConsent []ScriptPluginConsent `yaml:"scriptPluginConsent,omitempty"`
}

// AutoSaveEnabled reports whether automatic saving of kept changes is enabled (true when AutoSave is nil).
func (s EditorSettings) AutoSaveEnabled() bool {
	return s.AutoSave == nil || *s.AutoSave
}

// EffectiveInterfaceSize returns the active interface size, defaulting to InterfaceSizeDefault when unset.
func (s EditorSettings) EffectiveInterfaceSize() InterfaceSize {
	if s.InterfaceSize.Valid() {
		return s.InterfaceSize
	}
	return InterfaceSizeDefault
}

// ShowAgentChangesEnabled reports whether agent change outlines are drawn in the viewport while a review is open (true when ShowAgentChanges is nil).
func (s EditorSettings) ShowAgentChangesEnabled() bool {
	return s.ShowAgentChanges == nil || *s.ShowAgentChanges
}

// EffectiveNavigation3D returns the active 3D mouse navigation mapping, defaulting to Navigation3DDefault when unset.
func (s EditorSettings) EffectiveNavigation3D() Navigation3D {
	if s.Navigation3D.Valid() {
		return s.Navigation3D
	}
	return Navigation3DDefault
}

// EditorSettingsTab selects which page is active in EditorSettingsDialogView.
type EditorSettingsTab int

const (
	// EditorSettingsTabGeneral shows language, appearance, saving, and interface size settings.
	EditorSettingsTabGeneral EditorSettingsTab = iota
	// EditorSettingsTabViewport shows snapping, grid, agent change outlines, 3D navigation, and overlay legend choices.
	EditorSettingsTabViewport
	// EditorSettingsTabShortcuts shows searchable, scope-aware shortcut rebinding.
	EditorSettingsTabShortcuts
	// EditorSettingsTabBrief shows the Agent › Game brief (brief.yaml) page.
	EditorSettingsTabBrief
	// EditorSettingsTabRules shows the Agent › Project rules (AGENTS.md) page.
	EditorSettingsTabRules
)

// DefaultEditorSettings returns the default per-user editor settings: version 1, following the system language and appearance.
func DefaultEditorSettings() EditorSettings {
	return EditorSettings{
		Version:    SettingsVersion,
		Language:   LanguageSystem,
		Appearance: AppearanceSystem,
	}
}

const (
	fixEditorSettings      = "write editor settings as version: 1 or version: 2 with language (system, en, or zh) and appearance (system, light, or dark)"
	fixSettingsVersion     = "set version: 1 or version: 2"
	fixSettingsYAMLRef     = "write values directly without YAML anchors, aliases or merge keys"
	fixSettingsLanguage    = "set language to system, en, or zh"
	fixSettingsAppear      = "set appearance to system, light, or dark"
	fixSettingsUISize      = "set interfaceSize to compact, default, or large"
	fixSettingsNav3D       = "set navigation3D to default, blender, or maya"
	fixSettingsSnapNumeric = "use finite non-negative numbers for snap steps"
)

// ParseEditorSettings decodes and validates a versioned YAML editor settings document.
// Unknown fields, trailing YAML documents, YAML anchors/aliases/merge keys, missing or unsupported versions, and unknown language or appearance values are refused.
//
// Errors are *loaderr.Error values carrying the line, column, field path and fix; a caller that read data from a file names it with loaderr.WithFile.
func ParseEditorSettings(data []byte) (*EditorSettings, error) {
	s, err := parseEditorSettings(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixEditorSettings)
	}
	return s, nil
}

func parseEditorSettings(data []byte) (*EditorSettings, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("editor: empty settings document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var s EditorSettings
	if err := dec.Decode(&s); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("editor: empty settings document")
		}
		return nil, fmt.Errorf("editor: decode settings: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("editor: unexpected trailing YAML document in settings")
		}
		return nil, fmt.Errorf("editor: decode settings: %w", err)
	}
	if err := ValidateEditorSettings(&s); err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("editor: decode settings: %w", err)
	}
	if err := checkPlainSettingsNode(&root, s.Version); err != nil {
		return nil, err
	}
	return &s, nil
}

func checkPlainSettingsNode(n *yaml.Node, version int) error {
	if err := checkNoSettingsYAMLReferences(n); err != nil {
		return err
	}
	if err := checkDuplicateYAMLKeys(n); err != nil {
		return fmt.Errorf("editor: settings: %w", err)
	}
	doc := n
	if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 {
		doc = doc.Content[0]
	}
	if doc.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		key := doc.Content[i].Value
		val := doc.Content[i+1]
		if key == "version" {
			if want := strconv.Itoa(version); val.Value != want {
				return loaderr.Errorf("version", "write the version as "+want, "editor: settings version %q must be written as %s", val.Value, want)
			}
		}
	}
	return nil
}

func checkNoSettingsYAMLReferences(n *yaml.Node) error {
	if n.Kind == yaml.AliasNode {
		return &loaderr.Error{Line: n.Line, Column: n.Column, Problem: fmt.Sprintf("editor: settings line %d: YAML aliases are not allowed", n.Line), Fix: fixSettingsYAMLRef}
	}
	if n.Anchor != "" {
		return &loaderr.Error{Line: n.Line, Column: n.Column, Problem: fmt.Sprintf("editor: settings line %d: YAML anchors are not allowed", n.Line), Fix: fixSettingsYAMLRef}
	}
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 && c.Tag == "!!merge" {
			return &loaderr.Error{Line: c.Line, Column: c.Column, Problem: fmt.Sprintf("editor: settings line %d: YAML merge keys are not allowed", c.Line), Fix: fixSettingsYAMLRef}
		}
		if err := checkNoSettingsYAMLReferences(c); err != nil {
			return err
		}
	}
	return nil
}

// ValidateEditorSettings checks s against its editor settings schema version (SettingsVersion=1 or SettingsCurrentVersion=2).
func ValidateEditorSettings(s *EditorSettings) error {
	if s == nil {
		return errors.New("editor: nil settings")
	}
	switch {
	case s.Version >= SettingsVersion && s.Version <= SettingsCurrentVersion:
	case s.Version == 0:
		return loaderr.Errorf("version", fixSettingsVersion, "editor: settings is missing version (want %d..%d)", SettingsVersion, SettingsCurrentVersion)
	default:
		return loaderr.Errorf("version", fixSettingsVersion, "editor: unsupported settings version %d (want %d..%d)", s.Version, SettingsVersion, SettingsCurrentVersion)
	}
	if !s.Language.Valid() {
		return loaderr.Errorf("language", fixSettingsLanguage, "editor: invalid settings language %q (want system, en, or zh)", s.Language)
	}
	if !s.Appearance.Valid() {
		return loaderr.Errorf("appearance", fixSettingsAppear, "editor: invalid settings appearance %q (want system, light, or dark)", s.Appearance)
	}
	if s.InterfaceSize != "" && !s.InterfaceSize.Valid() {
		return loaderr.Errorf("interfaceSize", fixSettingsUISize, "editor: invalid settings interfaceSize %q (want compact, default, or large)", s.InterfaceSize)
	}
	if s.Snap != nil {
		if !isFiniteFloat32(s.Snap.GridSize) || s.Snap.GridSize < 0 {
			return loaderr.Errorf("snap.gridSize", fixSettingsSnapNumeric, "editor: invalid settings snap.gridSize %v (must be finite and non-negative)", s.Snap.GridSize)
		}
		if !isFiniteFloat32(s.Snap.RotationStepDeg) || s.Snap.RotationStepDeg < 0 {
			return loaderr.Errorf("snap.rotationStepDeg", fixSettingsSnapNumeric, "editor: invalid settings snap.rotationStepDeg %v (must be finite and non-negative)", s.Snap.RotationStepDeg)
		}
		if !isFiniteFloat32(s.Snap.ScaleStep) || s.Snap.ScaleStep < 0 {
			return loaderr.Errorf("snap.scaleStep", fixSettingsSnapNumeric, "editor: invalid settings snap.scaleStep %v (must be finite and non-negative)", s.Snap.ScaleStep)
		}
	}
	if s.Navigation3D != "" && !s.Navigation3D.Valid() {
		return loaderr.Errorf("navigation3D", fixSettingsNav3D, "editor: invalid settings navigation3D %q (want default, blender, or maya)", s.Navigation3D)
	}
	if s.ViewportOverlays != nil {
		seen := make(map[string]struct{}, len(*s.ViewportOverlays))
		for i, id := range *s.ViewportOverlays {
			if err := validateOverlayID(id); err != nil {
				return loaderr.Errorf(fmt.Sprintf("viewportOverlays[%d]", i), "use non-empty overlay IDs without spaces or control characters", "%v", err)
			}
			if _, dup := seen[id]; dup {
				return loaderr.Errorf(fmt.Sprintf("viewportOverlays[%d]", i), "remove duplicate overlay IDs", "editor: duplicate viewport overlay %q", id)
			}
			seen[id] = struct{}{}
		}
	}
	if len(s.HiddenOverlayKinds) > 0 {
		seen := make(map[string]struct{}, len(s.HiddenOverlayKinds))
		for i, raw := range s.HiddenOverlayKinds {
			if !OverlayLegendKind(raw).Valid() {
				return loaderr.Errorf(fmt.Sprintf("hiddenOverlayKinds[%d]", i), "use selection, agent, added, changed, removed, or problem", "editor: invalid hidden overlay kind %q", raw)
			}
			if _, dup := seen[raw]; dup {
				return loaderr.Errorf(fmt.Sprintf("hiddenOverlayKinds[%d]", i), "remove duplicate hidden overlay kinds", "editor: duplicate hidden overlay kind %q", raw)
			}
			seen[raw] = struct{}{}
		}
	}
	if s.OverlayLegend != nil {
		seen := make(map[string]struct{}, len(*s.OverlayLegend))
		for i, id := range *s.OverlayLegend {
			if !OverlayKind(id).IsLegendKind() {
				return loaderr.Errorf(fmt.Sprintf("overlayLegend[%d]", i), "use legend kinds selection, agent, added, changed, removed, or problem", "editor: invalid overlay legend kind %q", id)
			}
			if _, dup := seen[id]; dup {
				return loaderr.Errorf(fmt.Sprintf("overlayLegend[%d]", i), "remove duplicate overlay legend kinds", "editor: duplicate overlay legend kind %q", id)
			}
			seen[id] = struct{}{}
		}
	}
	for _, cmdID := range slices.Sorted(maps.Keys(s.Shortcuts)) {
		raw := s.Shortcuts[cmdID]
		if err := validateCommandID(cmdID); err != nil {
			return loaderr.Errorf("shortcuts."+cmdID, "use a valid command ID without spaces or control characters", "%v", err)
		}
		norm, err := NormalizeShortcut(raw)
		if err != nil {
			return loaderr.Errorf("shortcuts."+cmdID, "write a valid shortcut such as f, mod+s, or empty to unbind", "%v", err)
		}
		if err := validateRebindableShortcut(norm); err != nil {
			return loaderr.Errorf("shortcuts."+cmdID, "choose a non-reserved shortcut (escape, tab, and OS system keys cannot be bound)", "%v", err)
		}
	}
	if len(s.SeenTips) > 0 {
		seen := make(map[string]struct{}, len(s.SeenTips))
		for i, id := range s.SeenTips {
			if err := validateTipID(id); err != nil {
				return loaderr.Errorf(fmt.Sprintf("seenTips[%d]", i), "use non-empty tip IDs without spaces or control characters", "%v", err)
			}
			if _, dup := seen[id]; dup {
				return loaderr.Errorf(fmt.Sprintf("seenTips[%d]", i), "remove duplicate tip IDs", "editor: duplicate seen tip %q", id)
			}
			seen[id] = struct{}{}
		}
	}
	if err := validateAgentSettings(s.Agent, s.Version); err != nil {
		return err
	}
	if err := validateScriptPluginConsent(s.ScriptPluginConsent); err != nil {
		return err
	}
	return nil
}

func validateScriptPluginConsent(entries []ScriptPluginConsent) error {
	type key struct{ project, plugin string }
	seen := make(map[key]struct{}, len(entries))
	for i, c := range entries {
		prefix := fmt.Sprintf("scriptPluginConsent[%d]", i)
		if strings.TrimSpace(c.Project) == "" {
			return loaderr.Errorf(prefix+".project", "set project to the project's path or ID", "editor: script plugin consent %d has an empty project", i)
		}
		for _, r := range c.Project {
			if r < 0x20 || r == 0x7f {
				return loaderr.Errorf(prefix+".project", "remove control characters from project", "editor: script plugin consent %d project %q contains control characters", i, c.Project)
			}
		}
		if err := manifest.ValidateName(c.Plugin); err != nil {
			return loaderr.Errorf(prefix+".plugin", "use 1 to 64 lower-case ASCII letters, digits and '-', starting with a letter or digit", "editor: script plugin consent %d: %v", i, err)
		}
		k := key{c.Project, c.Plugin}
		if _, dup := seen[k]; dup {
			return loaderr.Errorf(prefix, "remove duplicate scriptPluginConsent entries", "editor: duplicate script plugin consent for project %q plugin %q", c.Project, c.Plugin)
		}
		seen[k] = struct{}{}
		seenCaps := make(map[string]struct{}, len(c.Capabilities))
		for j, capName := range c.Capabilities {
			if err := validateTipID(capName); err != nil {
				return loaderr.Errorf(fmt.Sprintf("%s.capabilities[%d]", prefix, j), "use non-empty capability names without spaces or control characters", "editor: script plugin consent %q: invalid capability %q", c.Plugin, capName)
			}
			if _, dup := seenCaps[capName]; dup {
				return loaderr.Errorf(fmt.Sprintf("%s.capabilities[%d]", prefix, j), "remove duplicate capability names", "editor: script plugin consent %q: duplicate capability %q", c.Plugin, capName)
			}
			seenCaps[capName] = struct{}{}
		}
	}
	return nil
}

func cloneScriptPluginConsent(entries []ScriptPluginConsent) []ScriptPluginConsent {
	if len(entries) == 0 {
		return nil
	}
	out := make([]ScriptPluginConsent, len(entries))
	for i, c := range entries {
		var caps []string
		if len(c.Capabilities) > 0 {
			caps = slices.Clone(c.Capabilities)
			slices.Sort(caps)
		}
		out[i] = ScriptPluginConsent{
			Project:      c.Project,
			Plugin:       c.Plugin,
			Capabilities: caps,
		}
	}
	slices.SortFunc(out, func(a, b ScriptPluginConsent) int {
		if cmp := strings.Compare(a.Project, b.Project); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Plugin, b.Plugin)
	})
	return out
}

// MigrateEditorSettings upgrades a valid version 1 or version 2 EditorSettings document to SettingsCurrentVersion (2), returning a cloned and validated copy.
func MigrateEditorSettings(s *EditorSettings) (*EditorSettings, error) {
	if err := ValidateEditorSettings(s); err != nil {
		return nil, err
	}
	cp := *s
	cp.Version = SettingsCurrentVersion
	cp.AutoSave = cloneBoolPtr(s.AutoSave)
	cp.ShowAgentChanges = cloneBoolPtr(s.ShowAgentChanges)
	if s.Snap != nil {
		sn := *s.Snap
		cp.Snap = &sn
	}
	if s.ViewportOverlays != nil {
		ov := slices.Clone(*s.ViewportOverlays)
		cp.ViewportOverlays = &ov
	}
	cp.HiddenOverlayKinds = slices.Clone(s.HiddenOverlayKinds)
	if s.OverlayLegend != nil {
		ol := slices.Clone(*s.OverlayLegend)
		cp.OverlayLegend = &ol
	}
	cp.Shortcuts = maps.Clone(s.Shortcuts)
	cp.SeenTips = slices.Clone(s.SeenTips)
	cp.Agent = cloneAgentSettings(s.Agent)
	cp.ScriptPluginConsent = cloneScriptPluginConsent(s.ScriptPluginConsent)
	if err := ValidateEditorSettings(&cp); err != nil {
		return nil, err
	}
	return &cp, nil
}

func validateTipID(id string) error {
	if id == "" {
		return errors.New("editor: tip ID is empty")
	}
	for _, r := range id {
		if r <= 0x20 || r == 0x7f {
			return fmt.Errorf("editor: tip ID %q contains whitespace or control characters", id)
		}
	}
	return nil
}

// EncodeEditorSettings validates s and writes deterministic 2-space YAML prefixed with SettingsSchemaComment.
func EncodeEditorSettings(s *EditorSettings) ([]byte, error) {
	if err := ValidateEditorSettings(s); err != nil {
		return nil, err
	}
	var shortcuts map[string]string
	if len(s.Shortcuts) > 0 {
		shortcuts = make(map[string]string, len(s.Shortcuts))
		for cmdID, raw := range s.Shortcuts {
			norm, err := NormalizeShortcut(raw)
			if err != nil {
				return nil, err
			}
			shortcuts[cmdID] = norm
		}
	}
	out := EditorSettings{
		Version:             s.Version,
		Language:            s.Language,
		Appearance:          s.Appearance,
		InterfaceSize:       s.InterfaceSize,
		Navigation3D:        s.Navigation3D,
		Shortcuts:           shortcuts,
		Agent:               cloneAgentSettings(s.Agent),
		ScriptPluginConsent: cloneScriptPluginConsent(s.ScriptPluginConsent),
	}
	if s.AutoSave != nil {
		v := *s.AutoSave
		out.AutoSave = &v
	}
	if s.Snap != nil {
		cp := *s.Snap
		out.Snap = &cp
	}
	if s.ShowAgentChanges != nil {
		v := *s.ShowAgentChanges
		out.ShowAgentChanges = &v
	}
	if len(s.SeenTips) > 0 {
		sorted := slices.Clone(s.SeenTips)
		slices.Sort(sorted)
		out.SeenTips = sorted
	}
	if s.ViewportOverlays != nil {
		sorted := slices.Clone(*s.ViewportOverlays)
		if sorted == nil {
			sorted = []string{}
		}
		slices.Sort(sorted)
		out.ViewportOverlays = &sorted
	}
	if len(s.HiddenOverlayKinds) > 0 {
		hidden := slices.Clone(s.HiddenOverlayKinds)
		slices.Sort(hidden)
		out.HiddenOverlayKinds = hidden
	}
	if s.OverlayLegend != nil {
		sorted := slices.Clone(*s.OverlayLegend)
		if sorted == nil {
			sorted = []string{}
		}
		slices.Sort(sorted)
		out.OverlayLegend = &sorted
	}
	var buf bytes.Buffer
	buf.WriteString(settingsSchemaComment(out.Version) + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&out); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("editor: encode settings: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("editor: encode settings: %w", err)
	}
	return buf.Bytes(), nil
}

// DefaultSettingsPath returns the per-user path outside any project where editor settings are stored (for example "$UserConfigDir/nsgo-game/editor.yaml").
func DefaultSettingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("editor: resolve user config directory: %w", err)
	}
	return filepath.Join(dir, "nsgo-game", "editor.yaml"), nil
}

// LoadEditorSettings reads and parses per-user editor settings from path.
func LoadEditorSettings(path string) (*EditorSettings, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s, err := ParseEditorSettings(data)
	if err != nil {
		return nil, loaderr.WithFile(err, path)
	}
	return s, nil
}

// SaveEditorSettings validates and atomically writes s as deterministic YAML to path, creating parent directories as needed.
func SaveEditorSettings(path string, s *EditorSettings) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("editor: settings path is empty")
	}
	data, err := EncodeEditorSettings(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("editor: create settings directory: %w", err)
	}
	return writeFileAtomic(path, data)
}

// Settings returns the editor's current per-user settings.
func (e *Editor) Settings() EditorSettings {
	if e == nil {
		return DefaultEditorSettings()
	}
	e.settingsMu.RLock()
	s := e.settings
	if s.Version == 0 {
		s.Version = SettingsVersion
	}
	if !s.Language.Valid() {
		s.Language = LanguageSystem
	}
	if !s.Appearance.Valid() {
		s.Appearance = AppearanceSystem
	}
	if s.AutoSave != nil {
		v := *s.AutoSave
		s.AutoSave = &v
	}
	if s.Snap != nil {
		cp := *s.Snap
		s.Snap = &cp
	}
	if s.ShowAgentChanges != nil {
		v := *s.ShowAgentChanges
		s.ShowAgentChanges = &v
	}
	if s.ViewportOverlays != nil {
		cp := slices.Clone(*s.ViewportOverlays)
		if cp == nil {
			cp = []string{}
		}
		s.ViewportOverlays = &cp
	}
	if len(s.HiddenOverlayKinds) > 0 {
		s.HiddenOverlayKinds = slices.Clone(s.HiddenOverlayKinds)
	} else {
		s.HiddenOverlayKinds = nil
	}
	if s.OverlayLegend != nil {
		cp := slices.Clone(*s.OverlayLegend)
		if cp == nil {
			cp = []string{}
		}
		s.OverlayLegend = &cp
	}
	if len(s.Shortcuts) > 0 {
		s.Shortcuts = maps.Clone(s.Shortcuts)
	} else {
		s.Shortcuts = nil
	}
	if len(s.SeenTips) > 0 {
		s.SeenTips = slices.Clone(s.SeenTips)
		slices.Sort(s.SeenTips)
	} else {
		s.SeenTips = nil
	}
	s.Agent = cloneAgentSettings(s.Agent)
	s.ScriptPluginConsent = cloneScriptPluginConsent(s.ScriptPluginConsent)
	e.settingsMu.RUnlock()
	return s
}

// Language returns the editor's configured language setting (LanguageSystem, LanguageEnglish, or LanguageChinese).
func (e *Editor) Language() Language {
	return e.Settings().Language
}

// Appearance returns the editor's configured appearance setting (AppearanceSystem, AppearanceLight, or AppearanceDark).
func (e *Editor) Appearance() Appearance {
	return e.Settings().Appearance
}

// AutoSave reports whether kept edits save automatically after AutoSaveDelay (default 2 s).
func (e *Editor) AutoSave() bool {
	return e.Settings().AutoSaveEnabled()
}

// InterfaceSize returns the configured editor interface size ("compact", "default", or "large").
func (e *Editor) InterfaceSize() InterfaceSize {
	return e.Settings().EffectiveInterfaceSize()
}

// InterfaceScale returns the active typography and control scale multiplier (0.9, 1.0, or 1.15).
func (e *Editor) InterfaceScale() float32 {
	return e.InterfaceSize().Scale()
}

func (e *Editor) normalizeSettingsLocked() {
	if e.settings.Version == 0 {
		e.settings.Version = SettingsVersion
	}
	if !e.settings.Language.Valid() {
		e.settings.Language = LanguageSystem
	}
	if !e.settings.Appearance.Valid() {
		e.settings.Appearance = AppearanceSystem
	}
}

// SetInterfaceSize updates the per-user editor interface size live. When SettingsPath is non-empty, the updated settings are persisted to SettingsPath.
func (e *Editor) SetInterfaceSize(size InterfaceSize) error {
	if e == nil {
		return nil
	}
	if !size.Valid() {
		return loaderr.Errorf("interfaceSize", fixSettingsUISize, "editor: invalid settings interfaceSize %q (want compact, default, or large)", size)
	}
	e.settingsMu.Lock()
	e.normalizeSettingsLocked()
	if e.settings.EffectiveInterfaceSize() == size && e.settings.InterfaceSize == size {
		e.settingsMu.Unlock()
		return nil
	}
	e.settings.InterfaceSize = size
	e.settingsMu.Unlock()
	if err := e.persistEditorSettings(); err != nil {
		e.notify()
		return err
	}
	e.notify()
	return nil
}

// ShowAgentChanges reports whether viewport outlines highlight agent changes while a review is open.
func (e *Editor) ShowAgentChanges() bool {
	return e.Settings().ShowAgentChangesEnabled()
}

// SetShowAgentChanges updates whether viewport outlines highlight agent changes while a review is open. When SettingsPath is non-empty, the updated settings are persisted to SettingsPath.
func (e *Editor) SetShowAgentChanges(show bool) error {
	if e == nil {
		return nil
	}
	e.settingsMu.Lock()
	e.normalizeSettingsLocked()
	changed := e.settings.ShowAgentChanges == nil || *e.settings.ShowAgentChanges != show
	v := show
	e.settings.ShowAgentChanges = &v
	e.settingsMu.Unlock()
	if !changed {
		return nil
	}
	if err := e.persistEditorSettings(); err != nil {
		e.notify()
		return err
	}
	e.notify()
	return nil
}

// Navigation3D returns the configured 3D viewport mouse navigation mapping ("default", "blender", or "maya").
func (e *Editor) Navigation3D() Navigation3D {
	return e.Settings().EffectiveNavigation3D()
}

// SetNavigation3D updates the 3D viewport mouse navigation mapping live. When SettingsPath is non-empty, the updated settings are persisted to SettingsPath.
func (e *Editor) SetNavigation3D(mode Navigation3D) error {
	if e == nil {
		return nil
	}
	if !mode.Valid() {
		return loaderr.Errorf("navigation3D", fixSettingsNav3D, "editor: invalid settings navigation3D %q (want default, blender, or maya)", mode)
	}
	e.settingsMu.Lock()
	e.normalizeSettingsLocked()
	if e.settings.EffectiveNavigation3D() == mode && e.settings.Navigation3D == mode {
		e.settingsMu.Unlock()
		return nil
	}
	e.settings.Navigation3D = mode
	e.settingsMu.Unlock()
	if err := e.persistEditorSettings(); err != nil {
		e.notify()
		return err
	}
	e.notify()
	return nil
}

// persistSnapToSettings updates EditorSettings.Snap from the live snap/grid fields and saves to SettingsPath when configured.
func (e *Editor) persistSnapToSettings() {
	if e == nil || e.SettingsPath == "" {
		return
	}
	snap := e.SnapSettings().normalizedForViewState()
	e.settingsMu.Lock()
	e.normalizeSettingsLocked()
	e.settings.Snap = snap
	e.settingsMu.Unlock()
	if err := e.persistEditorSettings(); err != nil {
		e.report(err)
	}
}

// SetAutoSave updates the per-user automatic saving preference live. When SettingsPath is non-empty, the updated settings are persisted to SettingsPath.
func (e *Editor) SetAutoSave(enabled bool) error {
	if e == nil {
		return nil
	}
	e.settingsMu.Lock()
	e.normalizeSettingsLocked()
	changed := e.settings.AutoSave == nil || *e.settings.AutoSave != enabled
	v := enabled
	e.settings.AutoSave = &v
	e.settingsMu.Unlock()
	if enabled {
		e.scheduleAutoSaveIfNeeded()
	} else {
		e.cancelAutoSaveTimer()
	}
	if !changed {
		return nil
	}
	if err := e.persistEditorSettings(); err != nil {
		e.notify()
		return err
	}
	e.notify()
	return nil
}

// Dark reports whether the editor is currently shown in dark appearance: when a UI scope is attached it reflects cx.Dark() (combining SetAppearance, SetSubtreeAppearance, and the system appearance); otherwise it reports Appearance() == AppearanceDark.
func (e *Editor) Dark() bool {
	if e == nil {
		return false
	}
	if e.scope != nil {
		return e.scope.Dark()
	}
	return e.Appearance() == AppearanceDark
}

// SetLanguage updates the editor's language setting live without a restart. When SettingsPath is non-empty, the updated settings are saved to SettingsPath.
func (e *Editor) SetLanguage(lang Language) error {
	if e == nil {
		return nil
	}
	if !lang.Valid() {
		return loaderr.Errorf("language", fixSettingsLanguage, "editor: invalid settings language %q (want system, en, or zh)", lang)
	}
	e.settingsMu.Lock()
	e.normalizeSettingsLocked()
	if e.settings.Language == lang {
		e.settingsMu.Unlock()
		return nil
	}
	e.settings.Language = lang
	e.settingsMu.Unlock()
	if err := e.persistEditorSettings(); err != nil {
		e.notify()
		return err
	}
	e.notify()
	return nil
}

// SetAppearance updates the editor's appearance setting live through NSGo's Scope.SetAppearance. When SettingsPath is non-empty, the updated settings are saved to SettingsPath.
func (e *Editor) SetAppearance(appearance Appearance) error {
	if e == nil {
		return nil
	}
	if !appearance.Valid() {
		return loaderr.Errorf("appearance", fixSettingsAppear, "editor: invalid settings appearance %q (want system, light, or dark)", appearance)
	}
	e.settingsMu.Lock()
	e.normalizeSettingsLocked()
	changed := e.settings.Appearance != appearance
	e.settings.Appearance = appearance
	e.settingsMu.Unlock()
	if e.scope != nil {
		e.scope.SetAppearance(appearance.CoreAppearance())
	}
	if !changed {
		return nil
	}
	if err := e.persistEditorSettings(); err != nil {
		e.notify()
		return err
	}
	e.notify()
	return nil
}

// ApplySettings validates and applies s to the editor without writing to disk.
// Refused when invoked on behalf of an agent because EditorSettings includes You-only agent limits and privacy switches.
func (e *Editor) ApplySettings(s EditorSettings) error {
	if e == nil {
		return nil
	}
	// Automation tool calls hold the actor marker for the duration of the call.
	if e.AgentMutating() || e.AgentActorActive() {
		return ErrAgentSettingsYouOnly
	}
	if err := ValidateEditorSettings(&s); err != nil {
		return err
	}
	if s.AutoSave != nil {
		v := *s.AutoSave
		s.AutoSave = &v
	}
	if s.Snap != nil {
		cp := *s.Snap
		s.Snap = &cp
	}
	if s.ShowAgentChanges != nil {
		v := *s.ShowAgentChanges
		s.ShowAgentChanges = &v
	}
	if s.ViewportOverlays != nil {
		cp := slices.Clone(*s.ViewportOverlays)
		if cp == nil {
			cp = []string{}
		}
		slices.Sort(cp)
		s.ViewportOverlays = &cp
	}
	if len(s.HiddenOverlayKinds) > 0 {
		cp := slices.Clone(s.HiddenOverlayKinds)
		slices.Sort(cp)
		s.HiddenOverlayKinds = cp
	} else {
		s.HiddenOverlayKinds = nil
	}
	if s.OverlayLegend != nil {
		cp := slices.Clone(*s.OverlayLegend)
		if cp == nil {
			cp = []string{}
		}
		slices.Sort(cp)
		s.OverlayLegend = &cp
	}
	if len(s.Shortcuts) > 0 {
		normalized := make(map[string]string, len(s.Shortcuts))
		for cmdID, raw := range s.Shortcuts {
			norm, err := NormalizeShortcut(raw)
			if err != nil {
				return err
			}
			normalized[cmdID] = norm
		}
		s.Shortcuts = normalized
	} else {
		s.Shortcuts = nil
	}
	if len(s.SeenTips) > 0 {
		cp := slices.Clone(s.SeenTips)
		slices.Sort(cp)
		s.SeenTips = cp
	} else {
		s.SeenTips = nil
	}
	s.Agent = cloneAgentSettings(s.Agent)
	s.ScriptPluginConsent = cloneScriptPluginConsent(s.ScriptPluginConsent)
	e.settingsMu.Lock()
	e.settings = s
	e.agent.builtInKeyChecked = false
	e.settingsMu.Unlock()
	e.assetGen.mu.Lock()
	if s.Agent != nil {
		e.assetGen.configured = cloneGeneratorConfigs(s.Agent.Generators)
	} else {
		e.assetGen.configured = nil
	}
	e.assetGen.rev++
	e.assetGen.mu.Unlock()
	if e.BuiltInEndpointIsLoopback() && len(e.agent.clients) == 0 && e.agent.mode != AgentModeNone {
		if e.agent.mode == "" {
			e.agent.mode = AgentModeAPIKey
		}
		if e.agent.status == AgentStatusNotConnected || e.agent.status == AgentStatusDisconnected {
			e.agent.status = AgentStatusConnected
			e.updateAgentAnnouncement()
		}
	}
	e.applyViewStateSnap(s.Snap)
	e.refreshAgentLimitStatus()
	e.syncOverlaysFromSettings()
	if s.AutoSaveEnabled() {
		e.scheduleAutoSaveIfNeeded()
	} else {
		e.cancelAutoSaveTimer()
	}
	e.syncFirstRunTipsFromSettings()
	if e.scope != nil {
		e.scope.SetAppearance(s.Appearance.CoreAppearance())
	}
	e.notify()
	return nil
}

// LoadSettings sets SettingsPath to path and loads per-user editor settings from it. If path does not exist yet, default settings are applied without error; if the file exists and is invalid, an error is returned without changing the current settings.
func (e *Editor) LoadSettings(path string) error {
	if e == nil {
		return nil
	}
	e.SettingsPath = path
	s, err := LoadEditorSettings(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return e.ApplySettings(DefaultEditorSettings())
		}
		return err
	}
	return e.ApplySettings(*s)
}

// LoadUserSettings loads per-user editor settings from DefaultSettingsPath(), creating no file until a setting is changed or saved.
func (e *Editor) LoadUserSettings() error {
	path, err := DefaultSettingsPath()
	if err != nil {
		return err
	}
	return e.LoadSettings(path)
}

// SaveSettings persists the editor's current settings to SettingsPath (or DefaultSettingsPath() when SettingsPath is empty).
func (e *Editor) SaveSettings() error {
	if e == nil {
		return nil
	}
	path := e.SettingsPath
	if path == "" {
		var err error
		path, err = DefaultSettingsPath()
		if err != nil {
			return err
		}
		e.SettingsPath = path
	}
	s := e.Settings()
	return SaveEditorSettings(path, &s)
}

// SettingsPage identifies a page in the unified Settings view (docs/design/editor/Settings.dc.html).
type SettingsPage string

const (
	// SettingsPageModels configures connected agents, built-in keychain API connection, and task routing (This computer, You only).
	SettingsPageModels SettingsPage = "models"
	// SettingsPageTools toggles every tool registered on the editor's MCP server and configures external MCP servers (This computer, You only).
	SettingsPageTools SettingsPage = "tools"
	// SettingsPageUsage tracks weekly agent requests against a limit, kept review share, local playtest runs, and outbound privacy switches (This computer, You only).
	SettingsPageUsage SettingsPage = "usage"
	// SettingsPageAutomations edits the project's shared automations.yaml rules, pause-for-today state, and natural-language drafts.
	SettingsPageAutomations SettingsPage = "automations"
	// SettingsPageProject edits game.yaml's project metadata, window, display, physics, autoload, and plugins.
	SettingsPageProject SettingsPage = "project"
	// SettingsPageInput edits game.yaml's input actions, bindings, touch/mouse regions, and axes.
	SettingsPageInput SettingsPage = "input"
	// SettingsPageAudio edits game.yaml's audio master level, buses, DSP effect chains, and live audition.
	SettingsPageAudio SettingsPage = "audio"
	// SettingsPageExport edits game.yaml's export output, platform presets, credits pre-flight, and release builds.
	SettingsPageExport SettingsPage = "export"
	// SettingsPagePermissions edits permissions.yaml's MCP agent permission profile and first-match-wins rules.
	SettingsPagePermissions SettingsPage = "permissions"
	// SettingsPageGeneral edits per-computer editor language, appearance, saving, and interface size preferences.
	SettingsPageGeneral SettingsPage = "general"
	// SettingsPageViewport edits per-computer snapping, grid, agent change outlines, 3D navigation, and overlay legend choices.
	SettingsPageViewport SettingsPage = "viewport"
	// SettingsPageShortcuts edits per-computer command keyboard shortcuts within a scope.
	SettingsPageShortcuts SettingsPage = "shortcuts"
	// SettingsPageBrief edits the project's brief.yaml game brief read by the agent.
	SettingsPageBrief SettingsPage = "brief"
	// SettingsPageRules edits the project's AGENTS.md rules read by the agent.
	SettingsPageRules SettingsPage = "rules"
)

// Valid reports whether p is a recognized Settings page.
func (p SettingsPage) Valid() bool {
	switch p {
	case SettingsPageModels, SettingsPageTools, SettingsPageUsage, SettingsPageAutomations, SettingsPageProject, SettingsPageInput, SettingsPageAudio, SettingsPageExport, SettingsPagePermissions, SettingsPageGeneral, SettingsPageViewport, SettingsPageShortcuts, SettingsPageBrief, SettingsPageRules:
		return true
	default:
		return false
	}
}

// IsAgentPage reports whether p is one of the per-computer Agent Settings pages (Models and connections, Tools, Usage and privacy).
func (p SettingsPage) IsAgentPage() bool {
	switch p {
	case SettingsPageModels, SettingsPageTools, SettingsPageUsage:
		return true
	default:
		return false
	}
}

// IsProjectPage reports whether p edits the open project's game.yaml rather than per-computer editor preferences.
func (p SettingsPage) IsProjectPage() bool {
	switch p {
	case SettingsPageProject, SettingsPageInput, SettingsPageAudio, SettingsPageExport:
		return true
	default:
		return false
	}
}

// SettingsOpen reports whether the unified Settings view is currently open.
func (e *Editor) SettingsOpen() bool {
	return e != nil && e.settingsOpen
}

// SettingsPage returns the active page of the unified Settings view, defaulting to SettingsPageGeneral.
func (e *Editor) SettingsPage() SettingsPage {
	if e == nil || !e.settingsPage.Valid() {
		return SettingsPageGeneral
	}
	return e.settingsPage
}

// OpenSettingsPage opens the unified Settings view on page (or switches to page if already open).
func (e *Editor) OpenSettingsPage(page SettingsPage) {
	if e == nil || !page.Valid() {
		return
	}
	e.CloseAskInPlace()
	prevOpen := e.settingsOpen
	prevPage := e.settingsPage
	if prevOpen && prevPage == page {
		return
	}
	if prevOpen && prevPage == SettingsPageInput && page != SettingsPageInput {
		e.resetInputMapTransient()
	}
	if prevOpen && prevPage == SettingsPageAudio && page != SettingsPageAudio {
		e.stopAudioAudition()
	}
	if page != SettingsPageShortcuts {
		e.shortcutCaptureActive = false
	}
	if !prevOpen && e.focus.ctrl != nil {
		e.focus.ctrl.captureSettingsOpener()
	}
	e.shortcutsSheetOpen = false
	e.settingsOpen = true
	e.settingsPage = page
	switch page {
	case SettingsPageShortcuts:
		e.editorSettingsTab = EditorSettingsTabShortcuts
	case SettingsPageViewport:
		e.editorSettingsTab = EditorSettingsTabViewport
	case SettingsPageGeneral:
		e.editorSettingsTab = EditorSettingsTabGeneral
	case SettingsPageBrief:
		e.editorSettingsTab = EditorSettingsTabBrief
	case SettingsPageRules:
		e.editorSettingsTab = EditorSettingsTabRules
	}
	switch page {
	case SettingsPageProject:
		if e.projectSettings.section == "" {
			e.projectSettings.section = ProjectSectionGeneral
		}
	case SettingsPageAudio:
		e.syncAudioMixer()
	case SettingsPageExport:
		e.syncExportPanel()
		e.CheckExportCredits()
		return
	case SettingsPagePermissions:
		e.ensurePermissionsInit()
	}
	e.notify()
}

// CloseSettings closes the unified Settings view, cancelling any active input key capture/drag and stopping audio audition when leaving the Audio buses page.
func (e *Editor) CloseSettings() {
	if e == nil || !e.settingsOpen {
		return
	}
	prevPage := e.settingsPage
	e.settingsOpen = false
	e.shortcutCaptureActive = false
	if prevPage == SettingsPageInput {
		e.resetInputMapTransient()
	}
	if prevPage == SettingsPageAudio {
		e.stopAudioAudition()
	}
	e.notify()
}

// SetSettingsOpen opens or closes the unified Settings view. Opening shows the previously active page (or SettingsPageProject when a project is open and no page has been selected yet).
func (e *Editor) SetSettingsOpen(open bool) {
	if e == nil {
		return
	}
	if !open {
		e.CloseSettings()
		return
	}
	page := e.settingsPage
	if !page.Valid() {
		if e.Project != nil {
			page = SettingsPageProject
		} else {
			page = SettingsPageGeneral
		}
	}
	e.OpenSettingsPage(page)
}

// EditorSettingsOpen reports whether the Settings view is currently open on an Editor or Agent page (General, Viewport, Shortcuts, Game brief, or Project rules).
func (e *Editor) EditorSettingsOpen() bool {
	return e != nil && e.settingsOpen && (e.settingsPage == SettingsPageGeneral || e.settingsPage == SettingsPageViewport || e.settingsPage == SettingsPageShortcuts || e.settingsPage == SettingsPageBrief || e.settingsPage == SettingsPageRules)
}

// SetEditorSettingsOpen opens the Settings view on the General page, or closes Settings when open is false and an editor preferences page is active.
func (e *Editor) SetEditorSettingsOpen(open bool) {
	if e == nil {
		return
	}
	if open {
		e.OpenSettingsPage(SettingsPageGeneral)
		return
	}
	if e.EditorSettingsOpen() {
		e.CloseSettings()
	}
}

// ToggleEditorSettings toggles the Settings view's General (editor preferences) page open or closed.
func (e *Editor) ToggleEditorSettings() {
	if e == nil {
		return
	}
	if e.EditorSettingsOpen() {
		e.CloseSettings()
		return
	}
	e.OpenSettingsPage(SettingsPageGeneral)
}

// EditorSettingsTab returns the active page in the Editor Settings dialog.
func (e *Editor) EditorSettingsTab() EditorSettingsTab {
	if e == nil {
		return EditorSettingsTabGeneral
	}
	return e.editorSettingsTab
}

// SetEditorSettingsTab switches the active page in the Editor Settings dialog.
func (e *Editor) SetEditorSettingsTab(tab EditorSettingsTab) {
	if e == nil {
		return
	}
	var target SettingsPage
	switch tab {
	case EditorSettingsTabViewport:
		target = SettingsPageViewport
	case EditorSettingsTabShortcuts:
		target = SettingsPageShortcuts
	case EditorSettingsTabBrief:
		target = SettingsPageBrief
	case EditorSettingsTabRules:
		target = SettingsPageRules
	default:
		target = SettingsPageGeneral
	}
	changed := e.editorSettingsTab != tab || e.settingsPage != target
	e.editorSettingsTab = tab
	if tab != EditorSettingsTabShortcuts {
		e.shortcutCaptureActive = false
	}
	if e.settingsOpen {
		e.OpenSettingsPage(target)
		return
	}
	e.settingsPage = target
	if changed {
		e.notify()
	}
}

// OpenViewportSettings opens the Settings view directly to the Viewport page.
func (e *Editor) OpenViewportSettings() {
	if e == nil {
		return
	}
	e.OpenSettingsPage(SettingsPageViewport)
}

// OpenShortcutsSettings opens the Settings view directly to the Shortcuts page.
func (e *Editor) OpenShortcutsSettings() {
	if e == nil {
		return
	}
	e.OpenSettingsPage(SettingsPageShortcuts)
}

// OpenBriefSettings opens the Settings view directly to Agent › Game brief (brief.yaml).
func (e *Editor) OpenBriefSettings() {
	if e == nil {
		return
	}
	e.OpenSettingsPage(SettingsPageBrief)
}

// OpenRulesSettings opens the Settings view directly to Agent › Project rules (AGENTS.md).
func (e *Editor) OpenRulesSettings() {
	if e == nil {
		return
	}
	e.OpenSettingsPage(SettingsPageRules)
}

// ShortcutsSheetOpen reports whether the ⌘/ Keyboard Shortcuts reference sheet is open.
func (e *Editor) ShortcutsSheetOpen() bool {
	return e != nil && e.shortcutsSheetOpen
}

// SetShortcutsSheetOpen opens or closes the ⌘/ Keyboard Shortcuts reference sheet.
func (e *Editor) SetShortcutsSheetOpen(open bool) {
	if e == nil || e.shortcutsSheetOpen == open {
		return
	}
	e.shortcutsSheetOpen = open
	if open {
		e.CloseSettings()
		e.shortcutCaptureActive = false
	}
	e.notify()
}

// ToggleShortcutsSheet toggles the ⌘/ Keyboard Shortcuts reference sheet open or closed.
func (e *Editor) ToggleShortcutsSheet() {
	if e == nil {
		return
	}
	e.SetShortcutsSheetOpen(!e.shortcutsSheetOpen)
}
