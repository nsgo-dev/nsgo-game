package launcher

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

// PluginAPIVersion is the launcher plugin API contract version supported by this build.
// Every Plugin registered via RegisterPlugin must set API to PluginAPIVersion.
const PluginAPIVersion = 1

var (
	// ErrPluginAPIMismatch reports a plugin whose API does not match PluginAPIVersion.
	ErrPluginAPIMismatch = errors.New("launcher: unsupported plugin API version")
	// ErrPluginDuplicate reports registering a plugin whose ID is already registered.
	ErrPluginDuplicate = errors.New("launcher: duplicate plugin id")
	// ErrPluginConflict reports a plugin contribution whose ID collides with an existing plugin.
	ErrPluginConflict = errors.New("launcher: plugin contribution conflict")
	// ErrPluginConsentRequired reports enabling a third-party/local plugin whose requested permissions have not yet been approved.
	ErrPluginConsentRequired = errors.New("launcher: plugin permissions require user consent")
	// ErrPluginNotFound reports an operation on an unknown plugin ID.
	ErrPluginNotFound = errors.New("launcher: plugin not found")
)

// PluginSource identifies where a registered plugin came from.
type PluginSource string

const (
	// PluginSourceBuiltin marks a first-party plugin bundled with the launcher.
	PluginSourceBuiltin PluginSource = "builtin"
	// PluginSourceGo marks a compiled Go plugin registered programmatically via RegisterPlugin.
	PluginSourceGo PluginSource = "go"
	// PluginSourceLocal marks a declarative or gameplugin manifest loaded from a local directory.
	PluginSourceLocal PluginSource = "local"
	// PluginSourceCatalog marks a plugin installed from the launcher's plugin catalog.
	PluginSourceCatalog PluginSource = "catalog"
)

// Valid reports whether s is a known PluginSource.
func (s PluginSource) Valid() bool {
	switch s {
	case PluginSourceBuiltin, PluginSourceGo, PluginSourceLocal, PluginSourceCatalog:
		return true
	default:
		return false
	}
}

// PluginPermission identifies one host capability a plugin requests.
type PluginPermission string

const (
	// PermProjectsRead grants read access to the workspace project list and metadata.
	PermProjectsRead PluginPermission = "projects.read"
	// PermProjectsWrite grants permission to add, edit, or switch engine versions on projects.
	PermProjectsWrite PluginPermission = "projects.write"
	// PermEnginesRead grants read access to installed NSGo engines and compatibility checks.
	PermEnginesRead PluginPermission = "engines.read"
	// PermBuildsRun grants permission to trigger project builds and append build logs.
	PermBuildsRun PluginPermission = "builds.run"
	// PermNetwork grants permission to contact external registries, stores, or release services.
	PermNetwork PluginPermission = "network"
	// PermShell grants permission to invoke external CLI tools on behalf of the user.
	PermShell PluginPermission = "shell"
	// PermUINav grants permission to contribute custom views to the launcher sidebar.
	PermUINav PluginPermission = "ui.nav"
	// PermUICommands grants permission to contribute commands to the command palette.
	PermUICommands PluginPermission = "ui.commands"
	// PermUIStatusBar grants permission to contribute items to the bottom status bar.
	PermUIStatusBar PluginPermission = "ui.statusbar"
)

// Valid reports whether p is a recognized launcher plugin permission.
func (p PluginPermission) Valid() bool {
	switch p {
	case PermProjectsRead, PermProjectsWrite, PermEnginesRead, PermBuildsRun,
		PermNetwork, PermShell, PermUINav, PermUICommands, PermUIStatusBar:
		return true
	default:
		return false
	}
}

// PluginSettingType classifies the control rendered for one plugin setting.
type PluginSettingType string

const (
	// SettingString renders a single-line text input.
	SettingString PluginSettingType = "string"
	// SettingBool renders a boolean toggle ("true" / "false").
	SettingBool PluginSettingType = "bool"
	// SettingSelect renders a fixed list of options.
	SettingSelect PluginSettingType = "select"
)

// Valid reports whether t is a supported PluginSettingType.
func (t PluginSettingType) Valid() bool {
	switch t {
	case SettingString, SettingBool, SettingSelect:
		return true
	default:
		return false
	}
}

// EventKind identifies a launcher lifecycle event delivered to active plugins.
type EventKind string

const (
	// EventViewChanged fires whenever the active launcher view changes.
	EventViewChanged EventKind = "view_changed"
	// EventProjectCreated fires after a new project is created in the workspace.
	EventProjectCreated EventKind = "project_created"
	// EventProjectOpened fires when a project is opened in the editor or project detail.
	EventProjectOpened EventKind = "project_opened"
	// EventBuildStarted fires when a project target build starts.
	EventBuildStarted EventKind = "build_started"
	// EventBuildFinished fires when a project target build finishes.
	EventBuildFinished EventKind = "build_finished"
	// EventEngineSwitched fires when a project's locked engine version changes.
	EventEngineSwitched EventKind = "engine_switched"
	// EventPluginEnabled fires after a plugin turns on.
	EventPluginEnabled EventKind = "plugin_enabled"
	// EventPluginDisabled fires after a plugin turns off.
	EventPluginDisabled EventKind = "plugin_disabled"
)

// Event carries context for a launcher lifecycle callback.
type Event struct {
	// Kind identifies what occurred.
	Kind EventKind
	// View is populated on EventViewChanged.
	View View
	// ProjectID is populated on project, build, and engine-switch events.
	ProjectID string
	// Target is populated on build events.
	Target TargetPlatform
	// Engine is populated on engine-switch events.
	Engine string
	// PluginID is populated on plugin enable/disable events.
	PluginID string
}

// PluginView describes a custom page contributed by an active plugin to the sidebar.
type PluginView struct {
	// ID uniquely identifies this view across all plugins.
	ID string
	// PluginID is filled automatically by RegisterPlugin.
	PluginID string
	// Title is the sidebar navigation label.
	Title string
	// TitleEN optionally replaces Title when the launcher is in English.
	TitleEN string
	// Icon optionally returns the SVG glyph shown in the sidebar.
	Icon func() *core.SVG
	// Render builds the native NSGo UI tree for this view.
	Render func(cx *core.Scope, l *Launcher) core.Node
}

// PluginCommand describes a command contributed by an active plugin to the command palette.
type PluginCommand struct {
	// ID uniquely identifies this command across all plugins.
	ID string
	// PluginID is filled automatically by RegisterPlugin.
	PluginID string
	// Title is the primary label displayed in the command palette.
	Title string
	// TitleEN optionally replaces Title when the launcher is in English.
	TitleEN string
	// Subtitle is the secondary hint shown on the right side of the row.
	Subtitle string
	// SubtitleEN optionally replaces Subtitle when the launcher is in English.
	SubtitleEN string
	// Run executes the command when selected.
	Run func(l *Launcher)
}

// PluginProjectAction describes a custom button contributed to Project Detail.
type PluginProjectAction struct {
	// ID uniquely identifies this project action across all plugins.
	ID string
	// PluginID is filled automatically by RegisterPlugin.
	PluginID string
	// Label is the button caption.
	Label string
	// LabelEN optionally replaces Label when the launcher is in English.
	LabelEN string
	// Run executes the action for the selected project.
	Run func(l *Launcher, proj Project)
}

// PluginStatusItem describes a live status badge contributed to the bottom status bar.
type PluginStatusItem struct {
	// ID uniquely identifies this status item across all plugins.
	ID string
	// PluginID is filled automatically by RegisterPlugin.
	PluginID string
	// Text returns the current text rendered in the status bar.
	Text func(l *Launcher) string
	// Tone is "accent", "ok", "warn", or "muted".
	Tone string
	// OnPress optionally runs when the user clicks the status item.
	OnPress func(l *Launcher)
}

// PluginSettingField declares one user-configurable setting for a plugin.
type PluginSettingField struct {
	// Key is the persisted setting name under plugins[].settings in launcher.yaml.
	Key string
	// Label is the display title in the Plugins settings drawer.
	Label string
	// LabelEN optionally replaces Label when the launcher is in English.
	LabelEN string
	// Description explains what the setting does.
	Description string
	// DescriptionEN optionally replaces Description when the launcher is in English.
	DescriptionEN string
	// Type is SettingString, SettingBool, or SettingSelect.
	Type PluginSettingType
	// Default is used when no override is saved in launcher.yaml.
	Default string
	// Options lists valid values for SettingSelect.
	Options []string
}

// Plugin defines a launcher extension that contributes views, commands, project
// actions, status bar items, starter templates, typed settings, and lifecycle hooks.
type Plugin struct {
	// ID uniquely identifies the plugin (1-64 lowercase ASCII letters, digits, and '-').
	ID string
	// Name is the human-readable plugin title.
	Name string
	// NameEN optionally replaces Name when the launcher is in English.
	NameEN string
	// Description summarizes what the plugin adds.
	Description string
	// DescriptionEN optionally replaces Description when the launcher is in English.
	DescriptionEN string
	// Version is the display version string (for example "1.0.0").
	Version string
	// Author names the plugin author or publisher.
	Author string
	// Module optionally names the backing Go module path.
	Module string
	// Homepage optionally links to documentation or source code.
	Homepage string
	// Engine optionally records a target NSGo engine constraint string.
	Engine string
	// API must equal PluginAPIVersion (1).
	API int
	// Source identifies where the plugin originated; defaults to PluginSourceGo.
	Source PluginSource
	// Path holds the local filesystem directory for local plugins.
	Path string
	// DefaultEnabled turns the plugin on automatically on first run when no saved state exists.
	DefaultEnabled bool
	// RequireConsent requires explicit user approval of Permissions before enabling.
	RequireConsent bool
	// Permissions lists the host capabilities this plugin requests.
	Permissions []PluginPermission
	// Views contributes custom sidebar pages while enabled.
	Views []PluginView
	// Commands contributes command palette entries while enabled.
	Commands []PluginCommand
	// ProjectActions contributes action buttons on Project Detail while enabled.
	ProjectActions []PluginProjectAction
	// StatusItems contributes live indicators to the bottom status bar while enabled.
	StatusItems []PluginStatusItem
	// Templates contributes extra starter templates while enabled.
	Templates []Template
	// Settings declares typed per-plugin settings persisted in launcher.yaml.
	Settings []PluginSettingField
	// OnEnable runs when the plugin transitions from disabled to enabled. Returning an error keeps the plugin disabled and records the error.
	OnEnable func(l *Launcher) error
	// OnDisable runs when the plugin transitions from enabled to disabled.
	OnDisable func(l *Launcher)
	// OnEvent receives launcher lifecycle events while the plugin is enabled.
	OnEvent func(l *Launcher, ev Event)
}

// PluginProblemKind classifies why a plugin cannot load or run.
type PluginProblemKind string

const (
	// PluginProblemAPIMismatch reports an incompatible Plugin.API version.
	PluginProblemAPIMismatch PluginProblemKind = "api_mismatch"
	// PluginProblemConsentRequired reports a plugin waiting for permission approval.
	PluginProblemConsentRequired PluginProblemKind = "consent_required"
	// PluginProblemLoadFailed reports a manifest parse or OnEnable failure.
	PluginProblemLoadFailed PluginProblemKind = "load_failed"
	// PluginProblemConflict reports a contribution ID collision.
	PluginProblemConflict PluginProblemKind = "conflict"
)

// PluginProblem describes one diagnostic surfaced in the Plugins UI and PluginProblems().
type PluginProblem struct {
	// PluginID identifies the affected plugin.
	PluginID string
	// Kind classifies the failure.
	Kind PluginProblemKind
	// Detail explains what went wrong.
	Detail string
}

// PluginRecord is an immutable UI-friendly snapshot of a registered plugin's state.
type PluginRecord struct {
	ID              string
	Name            string
	NameEN          string
	Description     string
	DescriptionEN   string
	Version         string
	Author          string
	Module          string
	Homepage        string
	Engine          string
	Source          PluginSource
	Path            string
	Enabled         bool
	RequireConsent  bool
	ConsentApproved bool
	Permissions     []PluginPermission
	Views           []PluginView
	Commands        []PluginCommand
	ProjectActions  []PluginProjectAction
	StatusItems     []PluginStatusItem
	Templates       []Template
	Settings        []PluginSettingField
	SettingValues   map[string]string
	LastError       string
}

// CatalogPlugin describes an installable plugin available in the Launcher catalog.
type CatalogPlugin struct {
	ID            string
	Name          string
	NameEN        string
	Description   string
	DescriptionEN string
	Version       string
	Author        string
	Category      string
	CategoryEN    string
	Permissions   []PluginPermission
	Installed     bool
	build         func() Plugin
}

// ProjectPluginEntry describes one plugin listed in a project's game.yaml or local plugin.yaml.
type ProjectPluginEntry struct {
	ProjectID   string
	ProjectName string
	Name        string
	Module      string
	Enabled     bool
	Status      string
}

// registeredPlugin is the internal mutable runtime slot for one plugin.
type registeredPlugin struct {
	plugin          Plugin
	enabled         bool
	consentApproved bool
	settings        map[string]string
	lastErr         string
}

// RegisterPlugin validates and registers a plugin with the launcher.
// On validation or contribution conflict, no state is modified and an error is returned.
func (l *Launcher) RegisterPlugin(p Plugin) error {
	if err := manifest.ValidateName(p.ID); err != nil {
		return fmt.Errorf("launcher: invalid plugin id %q: %w", p.ID, err)
	}
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("launcher: plugin %q requires a non-empty Name", p.ID)
	}
	if p.API != PluginAPIVersion {
		return fmt.Errorf("%w: plugin %q targets API %d (want %d)", ErrPluginAPIMismatch, p.ID, p.API, PluginAPIVersion)
	}
	if p.Source == "" {
		p.Source = PluginSourceGo
	}
	if !p.Source.Valid() {
		return fmt.Errorf("launcher: plugin %q has invalid source %q", p.ID, p.Source)
	}
	for _, perm := range p.Permissions {
		if !perm.Valid() {
			return fmt.Errorf("launcher: plugin %q requests unknown permission %q", p.ID, perm)
		}
	}

	// Copy and tag contributions with the owning plugin ID.
	views := make([]PluginView, len(p.Views))
	seenViews := map[string]bool{}
	for i, v := range p.Views {
		if strings.TrimSpace(v.ID) == "" || strings.TrimSpace(v.Title) == "" || v.Render == nil {
			return fmt.Errorf("launcher: plugin %q view[%d] requires ID, Title, and Render", p.ID, i)
		}
		if seenViews[v.ID] {
			return fmt.Errorf("%w: plugin %q declares duplicate view %q", ErrPluginConflict, p.ID, v.ID)
		}
		seenViews[v.ID] = true
		v.PluginID = p.ID
		views[i] = v
	}
	p.Views = views

	cmds := make([]PluginCommand, len(p.Commands))
	seenCmds := map[string]bool{}
	for i, c := range p.Commands {
		if strings.TrimSpace(c.ID) == "" || strings.TrimSpace(c.Title) == "" || c.Run == nil {
			return fmt.Errorf("launcher: plugin %q command[%d] requires ID, Title, and Run", p.ID, i)
		}
		if seenCmds[c.ID] {
			return fmt.Errorf("%w: plugin %q declares duplicate command %q", ErrPluginConflict, p.ID, c.ID)
		}
		seenCmds[c.ID] = true
		c.PluginID = p.ID
		cmds[i] = c
	}
	p.Commands = cmds

	acts := make([]PluginProjectAction, len(p.ProjectActions))
	seenActs := map[string]bool{}
	for i, a := range p.ProjectActions {
		if strings.TrimSpace(a.ID) == "" || strings.TrimSpace(a.Label) == "" || a.Run == nil {
			return fmt.Errorf("launcher: plugin %q project action[%d] requires ID, Label, and Run", p.ID, i)
		}
		if seenActs[a.ID] {
			return fmt.Errorf("%w: plugin %q declares duplicate project action %q", ErrPluginConflict, p.ID, a.ID)
		}
		seenActs[a.ID] = true
		a.PluginID = p.ID
		acts[i] = a
	}
	p.ProjectActions = acts

	stats := make([]PluginStatusItem, len(p.StatusItems))
	for i, s := range p.StatusItems {
		if strings.TrimSpace(s.ID) == "" || s.Text == nil {
			return fmt.Errorf("launcher: plugin %q status item[%d] requires ID and Text", p.ID, i)
		}
		s.PluginID = p.ID
		stats[i] = s
	}
	p.StatusItems = stats

	l.mu.Lock()
	if _, exists := l.pluginsByID[p.ID]; exists {
		l.mu.Unlock()
		return fmt.Errorf("%w: %q", ErrPluginDuplicate, p.ID)
	}
	// Pre-flight check contribution collisions across existing plugins.
	for _, existing := range l.pluginsByID {
		for _, ev := range existing.plugin.Views {
			if seenViews[ev.ID] {
				l.mu.Unlock()
				return fmt.Errorf("%w: view %q already registered by %q", ErrPluginConflict, ev.ID, existing.plugin.ID)
			}
		}
		for _, ec := range existing.plugin.Commands {
			if seenCmds[ec.ID] {
				l.mu.Unlock()
				return fmt.Errorf("%w: command %q already registered by %q", ErrPluginConflict, ec.ID, existing.plugin.ID)
			}
		}
		for _, ea := range existing.plugin.ProjectActions {
			if seenActs[ea.ID] {
				l.mu.Unlock()
				return fmt.Errorf("%w: project action %q already registered by %q", ErrPluginConflict, ea.ID, existing.plugin.ID)
			}
		}
	}

	// Build initial settings map from defaults, then apply any saved config values.
	settings := map[string]string{}
	for _, f := range p.Settings {
		settings[f.Key] = f.Default
	}
	wantEnabled := p.DefaultEnabled
	consentApproved := !p.RequireConsent
	for _, saved := range l.cfg.Plugins {
		if saved.ID == p.ID {
			wantEnabled = saved.Enabled
			if saved.ConsentApproved {
				consentApproved = true
			}
			for k, v := range saved.Settings {
				settings[k] = v
			}
			break
		}
	}

	slot := &registeredPlugin{
		plugin:          p,
		enabled:         false,
		consentApproved: consentApproved,
		settings:        settings,
	}
	l.pluginsByID[p.ID] = slot
	l.pluginOrder = append(l.pluginOrder, p.ID)
	var onEnable func(*Launcher) error
	if wantEnabled && (!p.RequireConsent || consentApproved) {
		slot.enabled = true
		onEnable = p.OnEnable
	}
	l.syncConfigPluginsLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	if onEnable != nil {
		if err := onEnable(l); err != nil {
			l.mu.Lock()
			if s, ok := l.pluginsByID[p.ID]; ok {
				s.enabled = false
				s.lastErr = err.Error()
				l.syncConfigPluginsLocked()
				subs := l.bumpLocked()
				l.mu.Unlock()
				l.notify(subs)
			} else {
				l.mu.Unlock()
			}
			return fmt.Errorf("launcher: enable plugin %q: %w", p.ID, err)
		}
	}
	return nil
}

// UnregisterPlugin disables and removes a registered plugin by ID.
func (l *Launcher) UnregisterPlugin(id string) error {
	l.mu.Lock()
	slot, ok := l.pluginsByID[id]
	if !ok {
		l.mu.Unlock()
		return fmt.Errorf("%w: %q", ErrPluginNotFound, id)
	}
	wasEnabled := slot.enabled
	onDisable := slot.plugin.OnDisable
	delete(l.pluginsByID, id)
	l.pluginOrder = slices.DeleteFunc(l.pluginOrder, func(x string) bool { return x == id })
	if l.activePluginViewID != "" {
		for _, v := range slot.plugin.Views {
			if v.ID == l.activePluginViewID {
				l.activePluginViewID = ""
				if l.view == ViewPluginHost {
					l.view = ViewPlugins
				}
				break
			}
		}
	}
	l.syncConfigPluginsLocked()
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	if wasEnabled && onDisable != nil {
		onDisable(l)
	}
	return nil
}

// SetPluginEnabled enables or disables a registered plugin and persists the choice.
func (l *Launcher) SetPluginEnabled(id string, enabled bool) error {
	l.mu.Lock()
	slot, ok := l.pluginsByID[id]
	if !ok {
		l.mu.Unlock()
		return fmt.Errorf("%w: %q", ErrPluginNotFound, id)
	}
	if slot.enabled == enabled {
		l.mu.Unlock()
		return nil
	}
	if enabled && slot.plugin.RequireConsent && !slot.consentApproved {
		l.mu.Unlock()
		return fmt.Errorf("%w: %q", ErrPluginConsentRequired, id)
	}
	var hookEnable func(*Launcher) error
	var hookDisable func(*Launcher)
	if enabled {
		slot.enabled = true
		slot.lastErr = ""
		hookEnable = slot.plugin.OnEnable
	} else {
		slot.enabled = false
		hookDisable = slot.plugin.OnDisable
		if l.view == ViewPluginHost {
			for _, v := range slot.plugin.Views {
				if v.ID == l.activePluginViewID {
					l.activePluginViewID = ""
					l.view = ViewPlugins
					break
				}
			}
		}
	}
	name := l.locLocked(slot.plugin.Name, slot.plugin.NameEN)
	l.syncConfigPluginsLocked()
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	if enabled && hookEnable != nil {
		if err := hookEnable(l); err != nil {
			l.mu.Lock()
			if s, ok := l.pluginsByID[id]; ok {
				s.enabled = false
				s.lastErr = err.Error()
				l.syncConfigPluginsLocked()
				l.persistLocked()
				subs := l.bumpLocked()
				l.mu.Unlock()
				l.notify(subs)
			} else {
				l.mu.Unlock()
			}
			l.Flash(fmt.Sprintf(l.tr("启用插件失败：%v", "Failed to enable plugin: %v"), err))
			return err
		}
	}
	if !enabled && hookDisable != nil {
		hookDisable(l)
	}

	if enabled {
		l.emitEvent(Event{Kind: EventPluginEnabled, PluginID: id})
		l.Flash(l.tr("已启用插件 ", "Enabled plugin ") + name)
	} else {
		l.emitEvent(Event{Kind: EventPluginDisabled, PluginID: id})
		l.Flash(l.tr("已停用插件 ", "Disabled plugin ") + name)
	}
	return nil
}

// ApprovePluginConsent records user approval for a plugin's requested permissions and enables it.
func (l *Launcher) ApprovePluginConsent(id string) error {
	l.mu.Lock()
	slot, ok := l.pluginsByID[id]
	if !ok {
		l.mu.Unlock()
		return fmt.Errorf("%w: %q", ErrPluginNotFound, id)
	}
	slot.consentApproved = true
	slot.lastErr = ""
	l.syncConfigPluginsLocked()
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	return l.SetPluginEnabled(id, true)
}

// SetPluginSetting updates one typed setting on a plugin and persists it to launcher.yaml.
func (l *Launcher) SetPluginSetting(id, key, value string) error {
	l.mu.Lock()
	slot, ok := l.pluginsByID[id]
	if !ok {
		l.mu.Unlock()
		return fmt.Errorf("%w: %q", ErrPluginNotFound, id)
	}
	var field *PluginSettingField
	for i := range slot.plugin.Settings {
		if slot.plugin.Settings[i].Key == key {
			field = &slot.plugin.Settings[i]
			break
		}
	}
	if field == nil {
		l.mu.Unlock()
		return fmt.Errorf("launcher: plugin %q has no setting %q", id, key)
	}
	switch field.Type {
	case SettingBool:
		if value != "true" && value != "false" {
			l.mu.Unlock()
			return fmt.Errorf("launcher: setting %q expects true or false, got %q", key, value)
		}
	case SettingSelect:
		if !slices.Contains(field.Options, value) {
			l.mu.Unlock()
			return fmt.Errorf("launcher: setting %q value %q not in options", key, value)
		}
	}
	slot.settings[key] = value
	l.syncConfigPluginsLocked()
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	return nil
}

// PluginSetting returns the current value of one setting key on a plugin.
func (l *Launcher) PluginSetting(id, key string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	slot, ok := l.pluginsByID[id]
	if !ok {
		return ""
	}
	return slot.settings[key]
}

// Plugins returns snapshots of all registered plugins in registration order.
func (l *Launcher) Plugins() []PluginRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]PluginRecord, 0, len(l.pluginOrder))
	for _, id := range l.pluginOrder {
		if slot, ok := l.pluginsByID[id]; ok {
			out = append(out, snapshotPlugin(slot))
		}
	}
	return out
}

// PluginByID returns the current snapshot of a single registered plugin.
func (l *Launcher) PluginByID(id string) (PluginRecord, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	slot, ok := l.pluginsByID[id]
	if !ok {
		return PluginRecord{}, false
	}
	return snapshotPlugin(slot), true
}

func snapshotPlugin(slot *registeredPlugin) PluginRecord {
	p := slot.plugin
	return PluginRecord{
		ID:              p.ID,
		Name:            p.Name,
		NameEN:          p.NameEN,
		Description:     p.Description,
		DescriptionEN:   p.DescriptionEN,
		Version:         p.Version,
		Author:          p.Author,
		Module:          p.Module,
		Homepage:        p.Homepage,
		Engine:          p.Engine,
		Source:          p.Source,
		Path:            p.Path,
		Enabled:         slot.enabled,
		RequireConsent:  p.RequireConsent,
		ConsentApproved: slot.consentApproved,
		Permissions:     slices.Clone(p.Permissions),
		Views:           slices.Clone(p.Views),
		Commands:        slices.Clone(p.Commands),
		ProjectActions:  slices.Clone(p.ProjectActions),
		StatusItems:     slices.Clone(p.StatusItems),
		Templates:       slices.Clone(p.Templates),
		Settings:        slices.Clone(p.Settings),
		SettingValues:   maps.Clone(slot.settings),
		LastError:       slot.lastErr,
	}
}

// PluginProblems reports all active plugin load errors and pending consent requirements.
func (l *Launcher) PluginProblems() []PluginProblem {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := slices.Clone(l.pluginLoadProblems)
	for _, id := range l.pluginOrder {
		slot, ok := l.pluginsByID[id]
		if !ok {
			continue
		}
		if slot.lastErr != "" {
			out = append(out, PluginProblem{
				PluginID: id,
				Kind:     PluginProblemLoadFailed,
				Detail:   slot.lastErr,
			})
		} else if slot.plugin.RequireConsent && !slot.consentApproved {
			out = append(out, PluginProblem{
				PluginID: id,
				Kind:     PluginProblemConsentRequired,
				Detail:   "awaiting permission approval",
			})
		}
	}
	return out
}

// PluginViews returns all sidebar views contributed by enabled plugins.
func (l *Launcher) PluginViews() []PluginView {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []PluginView
	for _, id := range l.pluginOrder {
		slot := l.pluginsByID[id]
		if slot != nil && slot.enabled {
			out = append(out, slot.plugin.Views...)
		}
	}
	return out
}

// ActivePluginView returns the currently open plugin-contributed view, if any.
func (l *Launcher) ActivePluginView() (PluginView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.activePluginViewID == "" {
		return PluginView{}, false
	}
	for _, id := range l.pluginOrder {
		slot := l.pluginsByID[id]
		if slot == nil || !slot.enabled {
			continue
		}
		for _, v := range slot.plugin.Views {
			if v.ID == l.activePluginViewID {
				return v, true
			}
		}
	}
	return PluginView{}, false
}

// OpenPluginView navigates to a custom view registered by an enabled plugin.
func (l *Launcher) OpenPluginView(viewID string) {
	l.mu.Lock()
	found := false
	for _, id := range l.pluginOrder {
		slot := l.pluginsByID[id]
		if slot == nil || !slot.enabled {
			continue
		}
		for _, v := range slot.plugin.Views {
			if v.ID == viewID {
				found = true
				break
			}
		}
	}
	if !found {
		l.mu.Unlock()
		return
	}
	l.prevView = l.view
	l.activePluginViewID = viewID
	l.view = ViewPluginHost
	l.closePopoversLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	l.emitEvent(Event{Kind: EventViewChanged, View: ViewPluginHost})
}

// PluginCommands returns all command palette entries contributed by enabled plugins.
func (l *Launcher) PluginCommands() []PluginCommand {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []PluginCommand
	for _, id := range l.pluginOrder {
		slot := l.pluginsByID[id]
		if slot != nil && slot.enabled {
			out = append(out, slot.plugin.Commands...)
		}
	}
	return out
}

// PluginProjectActions returns all project detail actions contributed by enabled plugins.
func (l *Launcher) PluginProjectActions() []PluginProjectAction {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []PluginProjectAction
	for _, id := range l.pluginOrder {
		slot := l.pluginsByID[id]
		if slot != nil && slot.enabled {
			out = append(out, slot.plugin.ProjectActions...)
		}
	}
	return out
}

// PluginStatusItems returns all bottom status bar items contributed by enabled plugins.
func (l *Launcher) PluginStatusItems() []PluginStatusItem {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []PluginStatusItem
	for _, id := range l.pluginOrder {
		slot := l.pluginsByID[id]
		if slot != nil && slot.enabled {
			out = append(out, slot.plugin.StatusItems...)
		}
	}
	return out
}

// PluginTemplates returns all extra starter templates contributed by enabled plugins.
func (l *Launcher) PluginTemplates() []Template {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Template
	for _, id := range l.pluginOrder {
		slot := l.pluginsByID[id]
		if slot != nil && slot.enabled {
			out = append(out, slot.plugin.Templates...)
		}
	}
	return out
}

// DiscoverPlugins scans dir for subdirectories containing launcher-plugin.yaml
// or plugin.yaml manifests and registers each discovered local plugin.
func (l *Launcher) DiscoverPlugins(dir string) error {
	expanded := expandHome(strings.TrimSpace(dir))
	if expanded == "" {
		return nil
	}
	entries, err := os.ReadDir(expanded)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var errs []error
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		sub := filepath.Join(expanded, entry.Name())
		insp, ierr := InspectPluginDir(sub)
		if ierr != nil {
			l.mu.Lock()
			l.pluginLoadProblems = append(l.pluginLoadProblems, PluginProblem{
				PluginID: entry.Name(),
				Kind:     PluginProblemLoadFailed,
				Detail:   ierr.Error(),
			})
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			errs = append(errs, ierr)
			continue
		}
		p := pluginFromInspection(insp)
		if rerr := l.RegisterPlugin(p); rerr != nil && !errors.Is(rerr, ErrPluginDuplicate) {
			errs = append(errs, rerr)
		}
	}
	return errors.Join(errs...)
}

// InstallLocalPlugin inspects a local plugin directory, registers it, and persists its record.
func (l *Launcher) InstallLocalPlugin(dir string) (*PluginRecord, error) {
	insp, err := InspectPluginDir(dir)
	if err != nil {
		return nil, err
	}
	p := pluginFromInspection(insp)
	if err := l.RegisterPlugin(p); err != nil {
		return nil, err
	}
	l.mu.Lock()
	l.showInstallPlugin = false
	l.installPluginErr = ""
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	l.AppendLog(LogSuccess, fmt.Sprintf("plugin install %s (%s) from %s", p.ID, insp.Kind, insp.Dir))
	l.Flash(l.tr("已安装本地插件 ", "Installed local plugin ") + l.loc(p.Name, p.NameEN))
	rec, _ := l.PluginByID(p.ID)
	return &rec, nil
}

// InstallCatalogPlugin installs and enables a plugin from the launcher's built-in catalog.
func (l *Launcher) InstallCatalogPlugin(id string) (*PluginRecord, error) {
	l.mu.Lock()
	var target *CatalogPlugin
	for i := range l.catalogPlugins {
		if l.catalogPlugins[i].ID == id {
			target = &l.catalogPlugins[i]
			break
		}
	}
	l.mu.Unlock()
	if target == nil || target.build == nil {
		return nil, fmt.Errorf("%w: catalog %q", ErrPluginNotFound, id)
	}
	p := target.build()
	p.Source = PluginSourceCatalog
	p.DefaultEnabled = true
	if err := l.RegisterPlugin(p); err != nil {
		return nil, err
	}
	l.mu.Lock()
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	l.AppendLog(LogSuccess, fmt.Sprintf("plugin install %s@%s (catalog)", p.ID, p.Version))
	l.Flash(l.tr("已安装并启用插件 ", "Installed & enabled plugin ") + l.loc(p.Name, p.NameEN))
	rec, _ := l.PluginByID(p.ID)
	return &rec, nil
}

// UninstallPlugin removes a non-builtin plugin from the launcher.
func (l *Launcher) UninstallPlugin(id string) error {
	l.mu.Lock()
	slot, ok := l.pluginsByID[id]
	if !ok {
		l.mu.Unlock()
		return fmt.Errorf("%w: %q", ErrPluginNotFound, id)
	}
	if slot.plugin.Source == PluginSourceBuiltin {
		l.mu.Unlock()
		return fmt.Errorf("launcher: builtin plugin %q cannot be uninstalled (disable it instead)", id)
	}
	name := l.locLocked(slot.plugin.Name, slot.plugin.NameEN)
	l.mu.Unlock()
	if err := l.UnregisterPlugin(id); err != nil {
		return err
	}
	l.AppendLog(LogInfo, fmt.Sprintf("plugin uninstall %s", id))
	l.Flash(l.tr("已卸载插件 ", "Uninstalled plugin ") + name)
	return nil
}

// CatalogPlugins returns all catalog plugins with live installation flags.
func (l *Launcher) CatalogPlugins() []CatalogPlugin {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]CatalogPlugin, 0, len(l.catalogPlugins))
	for _, cp := range l.catalogPlugins {
		item := cp
		_, item.Installed = l.pluginsByID[cp.ID]
		out = append(out, item)
	}
	return out
}

// ProjectPlugins inspects every workspace project for declared Go game plugins
// (from game.yaml plugins: when on disk, plus workspace seed defaults).
func (l *Launcher) ProjectPlugins() []ProjectPluginEntry {
	l.mu.Lock()
	projs := slices.Clone(l.projects)
	l.mu.Unlock()
	var out []ProjectPluginEntry
	for _, p := range projs {
		insp, err := InspectProjectDir(p.Path)
		if err == nil && len(insp.Plugins) > 0 {
			for _, pp := range insp.Plugins {
				out = append(out, ProjectPluginEntry{
					ProjectID:   p.ID,
					ProjectName: p.Name,
					Name:        pp.Name,
					Module:      pp.Module,
					Enabled:     pp.Enabled,
					Status:      "game.yaml",
				})
			}
			continue
		}
		// Seed representative project plugin references for the demo workspace projects.
		switch p.ID {
		case "orbit":
			out = append(out, ProjectPluginEntry{
				ProjectID:   p.ID,
				ProjectName: p.Name,
				Name:        "healthkit",
				Module:      "github.com/nsgo-dev/healthkit",
				Enabled:     true,
				Status:      "go.mod",
			})
		case "sandial":
			out = append(out, ProjectPluginEntry{
				ProjectID:   p.ID,
				ProjectName: p.Name,
				Name:        "dialogue-plus",
				Module:      "github.com/nsgo-dev/dialogue-plus",
				Enabled:     true,
				Status:      "go.mod",
			})
		}
	}
	return out
}

// Plugins UI filter / modal accessors

// PluginsTab returns the active Plugins page tab ("installed", "catalog", or "project").
func (l *Launcher) PluginsTab() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pluginsTab == "" {
		return "installed"
	}
	return l.pluginsTab
}

// SetPluginsTab switches the active tab on the Plugins page ("marketplace", "installed", "catalog", "project").
func (l *Launcher) SetPluginsTab(tab string) {
	l.mu.Lock()
	l.pluginsTab = tab
	l.confirmUninstallPlugin = ""
	needLoad := tab == "marketplace" && !l.marketLoaded && !l.marketLoading && l.hooks.LoadMarketplace != nil
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	if needLoad {
		l.RefreshMarketplace()
	}
}

// PluginsQuery returns the current search query on the Plugins page.
func (l *Launcher) PluginsQuery() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pluginsQuery
}

// SetPluginsQuery updates the search query on the Plugins page.
func (l *Launcher) SetPluginsQuery(q string) {
	l.mu.Lock()
	l.pluginsQuery = q
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ExpandedPluginID returns the plugin ID whose inline settings drawer is open.
func (l *Launcher) ExpandedPluginID() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.expandedPluginID
}

// TogglePluginSettingsDrawer expands or collapses a plugin's inline settings editor.
func (l *Launcher) TogglePluginSettingsDrawer(id string) {
	l.mu.Lock()
	if l.expandedPluginID == id {
		l.expandedPluginID = ""
	} else {
		l.expandedPluginID = id
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ConfirmUninstallPluginID returns the plugin ID awaiting two-step uninstall confirmation.
func (l *Launcher) ConfirmUninstallPluginID() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.confirmUninstallPlugin
}

// RequestUninstallPlugin implements two-step uninstall confirmation for the UI.
func (l *Launcher) RequestUninstallPlugin(id string) {
	l.mu.Lock()
	if l.confirmUninstallPlugin != id {
		l.confirmUninstallPlugin = id
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.confirmUninstallPlugin = ""
	l.mu.Unlock()
	_ = l.UninstallPlugin(id)
}

// CancelUninstallPlugin dismisses the plugin uninstall confirmation modal.
func (l *Launcher) CancelUninstallPlugin() {
	l.mu.Lock()
	if l.confirmUninstallPlugin == "" {
		l.mu.Unlock()
		return
	}
	l.confirmUninstallPlugin = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// OpenInstallPlugin opens the Install Local Plugin modal dialog.
func (l *Launcher) OpenInstallPlugin() {
	l.mu.Lock()
	l.closePopoversLocked()
	l.showInstallPlugin = true
	l.installPluginErr = ""
	if l.installPluginPath == "" {
		dir := l.cfg.PluginsDir
		if dir == "" {
			dir = "~/sdk/nsgo/plugins"
		}
		l.installPluginPath = filepath.Join(dir, "my-plugin")
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CloseInstallPlugin dismisses the Install Local Plugin modal dialog.
func (l *Launcher) CloseInstallPlugin() {
	l.mu.Lock()
	l.showInstallPlugin = false
	l.installPluginErr = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// InstallPluginModalState returns visibility, path input, live inspection, and error for the Install Local Plugin dialog.
func (l *Launcher) InstallPluginModalState() (show bool, path string, insp *PluginInspection, errMsg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.showInstallPlugin, l.installPluginPath, l.installPluginInsp, l.installPluginErr
}

// SetInstallPluginPath updates the local plugin directory path and runs live manifest inspection.
func (l *Launcher) SetInstallPluginPath(dir string) {
	insp, err := InspectPluginDir(dir)
	l.mu.Lock()
	l.installPluginPath = dir
	if err == nil {
		l.installPluginInsp = insp
		l.installPluginErr = ""
	} else {
		l.installPluginInsp = nil
		l.installPluginErr = ""
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SubmitInstallLocalPlugin installs the local plugin at the dialog's current path.
func (l *Launcher) SubmitInstallLocalPlugin() {
	l.mu.Lock()
	dir := l.installPluginPath
	l.mu.Unlock()
	if _, err := l.InstallLocalPlugin(dir); err != nil {
		l.mu.Lock()
		l.installPluginErr = err.Error()
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
	}
}

// RescanPluginsDir rescans cfg.PluginsDir for newly added local plugins.
func (l *Launcher) RescanPluginsDir() {
	l.mu.Lock()
	dir := l.cfg.PluginsDir
	l.pluginLoadProblems = nil
	l.mu.Unlock()
	err := l.DiscoverPlugins(dir)
	if err != nil {
		l.AppendLog(LogError, fmt.Sprintf("plugin scan %s: %v", dir, err))
		l.Flash(l.tr("扫描插件目录时发现问题，请查看日志", "Plugin scan reported issues; see logs"))
		return
	}
	l.AppendLog(LogInfo, fmt.Sprintf("plugin scan %s: ok", dir))
	l.Flash(l.tr("已重新扫描插件目录", "Rescanned plugins directory"))
}

// SetPluginsDir updates the local plugins directory in config and persists it.
func (l *Launcher) SetPluginsDir(dir string) {
	l.mu.Lock()
	l.cfg.PluginsDir = strings.TrimSpace(dir)
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

func (l *Launcher) emitEvent(ev Event) {
	l.mu.Lock()
	var handlers []func(*Launcher, Event)
	for _, id := range l.pluginOrder {
		slot := l.pluginsByID[id]
		if slot != nil && slot.enabled && slot.plugin.OnEvent != nil {
			handlers = append(handlers, slot.plugin.OnEvent)
		}
	}
	l.mu.Unlock()
	for _, fn := range handlers {
		fn(l, ev)
	}
}

func (l *Launcher) syncConfigPluginsLocked() {
	saved := make([]SavedPlugin, 0, len(l.pluginOrder))
	for _, id := range l.pluginOrder {
		slot, ok := l.pluginsByID[id]
		if !ok {
			continue
		}
		entry := SavedPlugin{
			ID:              slot.plugin.ID,
			Enabled:         slot.enabled,
			Source:          slot.plugin.Source,
			Path:            slot.plugin.Path,
			ConsentApproved: slot.consentApproved,
		}
		if len(slot.settings) > 0 {
			entry.Settings = maps.Clone(slot.settings)
		}
		saved = append(saved, entry)
	}
	slices.SortFunc(saved, func(a, b SavedPlugin) int {
		return strings.Compare(a.ID, b.ID)
	})
	l.cfg.Plugins = saved
}

func pluginFromInspection(insp *PluginInspection) Plugin {
	p := Plugin{
		ID:             insp.ID,
		Name:           insp.Name,
		NameEN:         insp.NameEN,
		Description:    insp.Description,
		DescriptionEN:  insp.DescriptionEN,
		Version:        insp.Version,
		Author:         insp.Author,
		Module:         insp.Module,
		API:            PluginAPIVersion,
		Source:         PluginSourceLocal,
		Path:           insp.Dir,
		DefaultEnabled: false,
		RequireConsent: len(insp.Permissions) > 0,
		Permissions:    slices.Clone(insp.Permissions),
	}
	if insp.Manifest != nil {
		p.Homepage = insp.Manifest.Homepage
		p.Engine = insp.Manifest.Engine
		for _, mc := range insp.Manifest.Commands {
			cmd := mc
			p.Commands = append(p.Commands, PluginCommand{
				ID:         p.ID + "." + cmd.ID,
				Title:      cmd.Title,
				TitleEN:    cmd.TitleEN,
				Subtitle:   cmd.Subtitle,
				SubtitleEN: cmd.SubtitleEN,
				Run: func(l *Launcher) {
					msg := cmd.Action
					if msg == "" {
						msg = l.loc(cmd.Title, cmd.TitleEN)
					}
					l.AppendLog(LogInfo, fmt.Sprintf("[plugin:%s] %s", p.ID, msg))
					l.Flash(fmt.Sprintf(l.tr("%s：%s", "%s: %s"), l.loc(p.Name, p.NameEN), msg))
				},
			})
		}
		for _, ma := range insp.Manifest.ProjectActions {
			act := ma
			hasShell := slices.Contains(p.Permissions, PermShell)
			p.ProjectActions = append(p.ProjectActions, PluginProjectAction{
				ID:      p.ID + "." + act.ID,
				Label:   act.Label,
				LabelEN: act.LabelEN,
				Run: func(l *Launcher, proj Project) {
					label := l.loc(act.Label, act.LabelEN)
					cmdLine := strings.TrimSpace(act.Command)
					if cmdLine == "" {
						l.AppendLog(LogInfo, fmt.Sprintf("[plugin:%s] (%s) %s", p.ID, proj.Name, label))
						l.Flash(fmt.Sprintf("%s · %s", proj.Name, label))
						return
					}
					if hasShell {
						fields := strings.Fields(cmdLine)
						if len(fields) > 0 {
							l.RunPluginCommand(p.ID, proj.Path, fields[0], fields[1:], proj.Name+" · "+label)
							return
						}
					}
					l.AppendLog(LogInfo, fmt.Sprintf("[plugin:%s] (%s) %s", p.ID, proj.Name, cmdLine))
					l.Flash(fmt.Sprintf("%s · %s", proj.Name, label))
				},
			})
		}
		for _, ms := range insp.Manifest.Settings {
			p.Settings = append(p.Settings, PluginSettingField{
				Key:           ms.Key,
				Label:         ms.Label,
				LabelEN:       ms.LabelEN,
				Description:   ms.Description,
				DescriptionEN: ms.DescriptionEN,
				Type:          ms.Type,
				Default:       ms.Default,
				Options:       slices.Clone(ms.Options),
			})
		}
	} else if insp.GameManifest != nil {
		gm := insp.GameManifest
		p.Homepage = gm.Repository
		p.Engine = gm.Engine
		p.Commands = append(p.Commands, PluginCommand{
			ID:       p.ID + ".inspect",
			Title:    "检查插件 " + gm.Name,
			TitleEN:  "Inspect plugin " + gm.Name,
			Subtitle: gm.Module,
			Run: func(l *Launcher) {
				l.AppendLog(LogInfo, fmt.Sprintf("[gameplugin:%s] module=%s engine=%s", gm.Name, gm.Module, gm.Engine))
				l.Flash(fmt.Sprintf(l.tr("Go 插件 %s (%s)", "Go plugin %s (%s)"), gm.Name, gm.Module))
			},
		})
	}
	return p
}

// DefaultBuiltinPlugins returns the bundled first-party plugins shipped with the launcher.
func DefaultBuiltinPlugins() []Plugin {
	return []Plugin{
		{
			ID:             "git-workbench",
			Name:           "Git 工作流助手",
			NameEN:         "Git Workbench",
			Description:    "在侧栏提供多项目 Git 分支总览视图，并在项目详情和命令面板加入快速拉取与状态检查。",
			DescriptionEN:  "Adds a sidebar overview of every project's Git branch, plus quick fetch and status checks in Project Detail and the command palette.",
			Version:        "1.0.0",
			Author:         "NSGo Team",
			Module:         "github.com/nsgo-dev/nsgo-game/pkg/launcher",
			Engine:         ">=0.4.0",
			API:            PluginAPIVersion,
			Source:         PluginSourceBuiltin,
			DefaultEnabled: false,
			Permissions:    []PluginPermission{PermProjectsRead, PermUINav, PermUICommands, PermUIStatusBar},
			Settings: []PluginSettingField{
				{
					Key:           "remote",
					Label:         "默认远端名称",
					LabelEN:       "Default remote",
					Description:   "执行拉取与状态检查时使用的 Git remote",
					DescriptionEN: "Git remote used by fetch and status checks",
					Type:          SettingString,
					Default:       "origin",
				},
				{
					Key:           "autoFetch",
					Label:         "打开项目时自动 fetch",
					LabelEN:       "Fetch when opening a project",
					Description:   "切入项目详情页时在日志记录远端分支状态",
					DescriptionEN: "Logs the remote branch status when Project Detail opens",
					Type:          SettingBool,
					Default:       "true",
				},
			},
			Views: []PluginView{
				{
					ID:      "git-workbench.overview",
					Title:   "Git 总览",
					TitleEN: "Git Overview",
					Icon:    lucide.GitBranch,
					Render: func(cx *core.Scope, l *Launcher) core.Node {
						return renderGitWorkbenchView(l)
					},
				},
			},
			Commands: []PluginCommand{
				{
					ID:         "git-workbench.fetch-all",
					Title:      "Git：拉取全部工作台项目",
					TitleEN:    "Git: Fetch all workspace projects",
					Subtitle:   "插件 · git-workbench",
					SubtitleEN: "Plugin · git-workbench",
					Run: func(l *Launcher) {
						remote := l.PluginSetting("git-workbench", "remote")
						if remote == "" {
							remote = "origin"
						}
						l.RunGitFetchAll(remote)
					},
				},
			},
			ProjectActions: []PluginProjectAction{
				{
					ID:      "git-workbench.status",
					Label:   "Git 状态",
					LabelEN: "Git Status",
					Run: func(l *Launcher, proj Project) {
						l.RunPluginCommand("git-workbench", proj.Path, "git", []string{"status", "-sb"}, proj.Name+" · "+l.tr("Git 状态", "Git status"))
					},
				},
			},
			StatusItems: []PluginStatusItem{
				{
					ID:   "git-workbench.branch",
					Tone: "ok",
					Text: func(l *Launcher) string {
						return fmt.Sprintf("Git · %d %s", len(l.Projects()), l.tr("仓库", "repos"))
					},
					OnPress: func(l *Launcher) {
						l.OpenPluginView("git-workbench.overview")
					},
				},
			},
		},
		{
			ID:             "steam-packager",
			Name:           "Steam 发布助手",
			NameEN:         "Steam Packager",
			Description:    "为项目生成 Steam Input VDF 与 Depot 构建清单，并检查 AppID 和 Steamworks 配置。",
			DescriptionEN:  "Generates Steam Input VDF and depot build manifests for a project, and checks its AppID and Steamworks setup.",
			Version:        "0.9.0",
			Author:         "NSGo Team",
			Module:         "github.com/nsgo-dev/nsgo-game/pkg/online/steam",
			Engine:         ">=0.4.0",
			API:            PluginAPIVersion,
			Source:         PluginSourceBuiltin,
			DefaultEnabled: false,
			Permissions:    []PluginPermission{PermProjectsRead, PermBuildsRun, PermUICommands},
			Settings: []PluginSettingField{
				{
					Key:           "branch",
					Label:         "默认 Steam 分支",
					LabelEN:       "Default Steam branch",
					Description:   "上传 Depot 时默认设置的分支名",
					DescriptionEN: "Branch set by default when uploading a depot",
					Type:          SettingSelect,
					Default:       "beta",
					Options:       []string{"default", "beta", "staging"},
				},
			},
			Commands: []PluginCommand{
				{
					ID:       "steam-packager.vdf",
					Title:    "Steam：生成输入动作 VDF",
					TitleEN:  "Steam: Generate input action VDF",
					Subtitle: "game steam actions",
					Run: func(l *Launcher) {
						proj := l.SelectedProject()
						l.RunPluginGameTool("steam-packager", proj.Path, []string{"steam", "actions"}, proj.Name+" · Steam VDF")
					},
				},
			},
			ProjectActions: []PluginProjectAction{
				{
					ID:      "steam-packager.check",
					Label:   "Steam 打包检查",
					LabelEN: "Steam Package Check",
					Run: func(l *Launcher, proj Project) {
						l.RunPluginGameTool("steam-packager", proj.Path, []string{"check"}, proj.Name+" · "+l.tr("Steam 打包检查", "Steam package check"))
					},
				},
			},
		},
	}
}

// The English names and descriptions of the catalog plugins, shared by each catalog entry and the plugin it installs.
const (
	itchButlerNameEN             = "itch.io Butler Publisher"
	itchButlerDescriptionEN      = "Pushes Web, Windows and macOS builds to itch.io channels with butler in one step."
	arcadeTemplatesNameEN        = "Arcade Template Pack"
	arcadeTemplatesDescriptionEN = "Adds pinball (pinball2d) and brick-breaker (breakout2d) starter templates to the template catalog and the new-project wizard."
	kilnBlenderNameEN            = "Kiln ↔ Blender Bridge"
	kilnBlenderDescriptionEN     = "Exports Blender .blend assets via tools/blender/export_glb.py into resources/ and runs game check."
	perfProfilerNameEN           = "Size & Frame Rate Profiler"
	perfProfilerDescriptionEN    = "Adds the game size budget check and a 60 fps frame-time monitor to the command palette and the status bar."
)

func defaultCatalogPlugins() []CatalogPlugin {
	return []CatalogPlugin{
		{
			ID:            "itch-butler",
			Name:          "itch.io Butler 发布器",
			NameEN:        itchButlerNameEN,
			Description:   "通过 butler 一键推送 Web / Windows / macOS 构建产物到 itch.io 渠道。",
			DescriptionEN: itchButlerDescriptionEN,
			Version:       "1.2.0",
			Author:        "nsgo-community",
			Category:      "发布",
			CategoryEN:    "Publishing",
			Permissions:   []PluginPermission{PermProjectsRead, PermBuildsRun, PermNetwork, PermUICommands},
			build: func() Plugin {
				return Plugin{
					ID:            "itch-butler",
					Name:          "itch.io Butler 发布器",
					NameEN:        itchButlerNameEN,
					Description:   "通过 butler 一键推送 Web / Windows / macOS 构建产物到 itch.io 渠道。",
					DescriptionEN: itchButlerDescriptionEN,
					Version:       "1.2.0",
					Author:        "nsgo-community",
					API:           PluginAPIVersion,
					Source:        PluginSourceCatalog,
					Permissions:   []PluginPermission{PermProjectsRead, PermBuildsRun, PermNetwork, PermUICommands},
					Settings: []PluginSettingField{
						{Key: "channel", Label: "默认渠道", LabelEN: "Default channel", Description: "butler push 的目标渠道后缀", DescriptionEN: "Channel suffix butler push uploads to", Type: SettingSelect, Default: "html5", Options: []string{"html5", "win-x64", "osx-arm64"}},
					},
					Commands: []PluginCommand{
						{
							ID:         "itch-butler.push",
							Title:      "itch.io：推送当前项目到 Butler",
							TitleEN:    "itch.io: Push the current project with Butler",
							Subtitle:   "插件 · itch-butler",
							SubtitleEN: "Plugin · itch-butler",
							Run: func(l *Launcher) {
								proj := l.SelectedProject()
								ch := l.PluginSetting("itch-butler", "channel")
								l.RunPluginCommand("itch-butler", proj.Path, "butler", []string{"push", "dist", proj.Repo + ":" + ch}, proj.Name+" → itch.io")
							},
						},
					},
					ProjectActions: []PluginProjectAction{
						{
							ID:      "itch-butler.deploy",
							Label:   "推送 itch.io",
							LabelEN: "Push to itch.io",
							Run: func(l *Launcher, proj Project) {
								ch := l.PluginSetting("itch-butler", "channel")
								l.RunPluginCommand("itch-butler", proj.Path, "butler", []string{"push", "dist", proj.Repo + ":" + ch}, proj.Name+" → itch.io")
							},
						},
					},
				}
			},
		},
		{
			ID:            "arcade-templates",
			Name:          "街机模板扩展包",
			NameEN:        arcadeTemplatesNameEN,
			Description:   "为模板目录和新建项目向导额外增加弹珠台（pinball2d）与打砖块（breakout2d）起始模板。",
			DescriptionEN: arcadeTemplatesDescriptionEN,
			Version:       "1.0.1",
			Author:        "nsgo-community",
			Category:      "模板",
			CategoryEN:    "Templates",
			Permissions:   []PluginPermission{PermProjectsWrite},
			build: func() Plugin {
				return Plugin{
					ID:            "arcade-templates",
					Name:          "街机模板扩展包",
					NameEN:        arcadeTemplatesNameEN,
					Description:   "为模板目录和新建项目向导额外增加弹珠台（pinball2d）与打砖块（breakout2d）起始模板。",
					DescriptionEN: arcadeTemplatesDescriptionEN,
					Version:       "1.0.1",
					Author:        "nsgo-community",
					API:           PluginAPIVersion,
					Source:        PluginSourceCatalog,
					Permissions:   []PluginPermission{PermProjectsWrite},
					Templates: []Template{
						{
							ID:          "pinball2d",
							Name:        "物理弹珠台",
							TitleEN:     "Pinball 2D",
							Category:    "2d",
							Tags:        "2D · 插件",
							TagsEN:      "2D · Plugin",
							Reference:   "Neon Flipper",
							Description: "带左右挡板、弹射器、计分倍率与碰撞音效的 2D 刚体弹珠台模板。",
							SummaryEN:   "2D rigid-body pinball table with flippers, bumpers, combo multipliers, and audio.",
						},
						{
							ID:          "breakout2d",
							Name:        "街机打砖块",
							TitleEN:     "Breakout 2D",
							Category:    "2d",
							Tags:        "2D · 插件",
							TagsEN:      "2D · Plugin",
							Reference:   "Prism Wall",
							Description: "多关卡砖块矩阵、道具掉落与粒子击碎效果的经典街机模板。",
							SummaryEN:   "Classic brick-breaker starter with YAML brick layouts, power-ups, and particle bursts.",
						},
					},
				}
			},
		},
		{
			ID:            "kiln-blender-sync",
			Name:          "Kiln ↔ Blender 桥接",
			NameEN:        kilnBlenderNameEN,
			Description:   "通过 tools/blender/export_glb.py 无头导出 Blender .blend 资产到 resources/，并自动执行 game check 校验。",
			DescriptionEN: kilnBlenderDescriptionEN,
			Version:       "1.0.0",
			Author:        "nsgo-community",
			Category:      "建模",
			CategoryEN:    "Modeling",
			Permissions:   []PluginPermission{PermProjectsRead, PermProjectsWrite, PermBuildsRun, PermShell, PermUICommands},
			build: func() Plugin {
				return Plugin{
					ID:            "kiln-blender-sync",
					Name:          "Kiln ↔ Blender 桥接",
					NameEN:        kilnBlenderNameEN,
					Description:   "通过 tools/blender/export_glb.py 无头导出 Blender .blend 资产到 resources/，并自动执行 game check 校验。",
					DescriptionEN: kilnBlenderDescriptionEN,
					Version:       "1.0.0",
					Author:        "nsgo-community",
					API:           PluginAPIVersion,
					Source:        PluginSourceCatalog,
					Permissions:   []PluginPermission{PermProjectsRead, PermProjectsWrite, PermBuildsRun, PermShell, PermUICommands},
					Settings: []PluginSettingField{
						{Key: "blenderBin", Label: "Blender 可执行路径", LabelEN: "Blender executable", Description: "用于无头导出 .glb 的 Blender 命令", DescriptionEN: "Blender command used for headless .glb export", Type: SettingString, Default: "blender"},
						{Key: "exportScript", Label: "导出脚本路径", LabelEN: "Export script path", Description: "可选：覆盖默认的 tools/blender/export_glb.py 路径", DescriptionEN: "Optional override for tools/blender/export_glb.py", Type: SettingString, Default: ""},
						{Key: "sourceDir", Label: "源文件目录", LabelEN: "Source .blend directory", Description: "存放 .blend 源文件的相对目录（默认 art）", DescriptionEN: "Project-relative directory containing .blend sources (default art)", Type: SettingString, Default: "art"},
						{Key: "outputDir", Label: "输出目录", LabelEN: "Output .glb directory", Description: "导出 .glb 到 resources/ 下的目标目录（默认 resources/models）", DescriptionEN: "Project-relative output directory under resources/ (default resources/models)", Type: SettingString, Default: "resources/models"},
						{Key: "materialYAML", Label: "生成 .material.yaml", LabelEN: "Emit .material.yaml sidecars", Description: "导出时同时生成材质旁注文件", DescriptionEN: "Emit deterministic .material.yaml sidecars alongside exported GLBs", Type: SettingBool, Default: "false"},
						{Key: "importYAML", Label: "生成 .import.yaml", LabelEN: "Emit .import.yaml sidecars", Description: "导出时同时生成导入设置旁注文件", DescriptionEN: "Emit deterministic .glb.import.yaml sidecars alongside exported GLBs", Type: SettingBool, Default: "false"},
					},
					Commands: []PluginCommand{
						{
							ID:         "kiln-blender-sync.export",
							Title:      "Kiln：导出 Blender .blend 资产并运行 game check",
							TitleEN:    "Kiln: Export Blender .blend assets and run game check",
							Subtitle:   "插件 · kiln-blender-sync",
							SubtitleEN: "Plugin · kiln-blender-sync",
							Run: func(l *Launcher) {
								l.runKilnBlenderSync(l.SelectedProject())
							},
						},
					},
					ProjectActions: []PluginProjectAction{
						{
							ID:      "kiln-blender-sync.sync",
							Label:   "同步 Blender",
							LabelEN: "Sync Blender",
							Run: func(l *Launcher, proj Project) {
								l.runKilnBlenderSync(proj)
							},
						},
					},
				}
			},
		},
		{
			ID:            "perf-profiler",
			Name:          "包体与帧率分析器",
			NameEN:        perfProfilerNameEN,
			Description:   "在命令面板和状态栏展示 game size 预算检查与 60 fps 帧时间监控入口。",
			DescriptionEN: perfProfilerDescriptionEN,
			Version:       "1.1.0",
			Author:        "NSGo Team",
			Category:      "性能",
			CategoryEN:    "Performance",
			Permissions:   []PluginPermission{PermProjectsRead, PermBuildsRun, PermUICommands, PermUIStatusBar},
			build: func() Plugin {
				return Plugin{
					ID:            "perf-profiler",
					Name:          "包体与帧率分析器",
					NameEN:        perfProfilerNameEN,
					Description:   "在命令面板和状态栏展示 game size 预算检查与 60 fps 帧时间监控入口。",
					DescriptionEN: perfProfilerDescriptionEN,
					Version:       "1.1.0",
					Author:        "NSGo Team",
					API:           PluginAPIVersion,
					Source:        PluginSourceCatalog,
					Permissions:   []PluginPermission{PermProjectsRead, PermBuildsRun, PermUICommands, PermUIStatusBar},
					Commands: []PluginCommand{
						{
							ID:         "perf-profiler.size-check",
							Title:      "性能：运行 game size 包体预算检查",
							TitleEN:    "Performance: Run the game size budget check",
							Subtitle:   "插件 · perf-profiler",
							SubtitleEN: "Plugin · perf-profiler",
							Run: func(l *Launcher) {
								proj := l.SelectedProject()
								l.RunPluginGameTool("perf-profiler", proj.Path, []string{"size"}, proj.Name+" · game size")
							},
						},
					},
					StatusItems: []PluginStatusItem{
						{
							ID:   "perf-profiler.budget",
							Tone: "accent",
							Text: func(l *Launcher) string { return "game size" },
							OnPress: func(l *Launcher) {
								proj := l.SelectedProject()
								l.RunPluginGameTool("perf-profiler", proj.Path, []string{"size"}, proj.Name+" · game size")
							},
						},
					},
				}
			},
		},
	}
}

type blenderExportTarget struct {
	blendPath string
	outputGLB string
	relSource string
}

// locateBlenderExportScript resolves tools/blender/export_glb.py from an explicit
// plugin setting or by searching project, repoDir, ancestor, working, and executable directories.
func locateBlenderExportScript(projectDir, repoDir, configured string) (string, error) {
	expandedProj := expandHome(strings.TrimSpace(projectDir))
	expandedRepo := expandHome(strings.TrimSpace(repoDir))
	trimmed := strings.TrimSpace(configured)
	if trimmed != "" {
		cand := expandHome(trimmed)
		if !filepath.IsAbs(cand) && expandedProj != "" {
			cand = filepath.Join(expandedProj, cand)
		}
		info, err := os.Stat(cand)
		if err != nil || info.IsDir() {
			return "", fmt.Errorf("configured exportScript %q not found", cand)
		}
		return filepath.Clean(cand), nil
	}

	relScript := filepath.Join("tools", "blender", "export_glb.py")
	searchRoots := make([]string, 0, 16)
	addAncestors := func(start string, maxLevels int) {
		if start == "" {
			return
		}
		cur := filepath.Clean(start)
		for range maxLevels {
			searchRoots = append(searchRoots, cur)
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}
	addAncestors(expandedProj, 6)
	addAncestors(expandedRepo, 4)
	if wd, err := os.Getwd(); err == nil {
		addAncestors(wd, 6)
	}
	if exe, err := os.Executable(); err == nil {
		addAncestors(filepath.Dir(exe), 4)
	}

	seen := make(map[string]bool, len(searchRoots))
	for _, root := range searchRoots {
		if seen[root] {
			continue
		}
		seen[root] = true
		cand := filepath.Join(root, relScript)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return filepath.Clean(cand), nil
		}
	}
	return "", fmt.Errorf("export script %q not found (set kiln-blender-sync exportScript or include tools/blender/export_glb.py)", filepath.ToSlash(relScript))
}

// resolveContainedSubdir resolves relDir inside projectDir and refuses absolute
// paths or ".." traversal escaping projectDir.
func resolveContainedSubdir(projectDir, relDir, fallback, field string) (string, error) {
	raw := strings.TrimSpace(relDir)
	if raw == "" {
		raw = fallback
	}
	if filepath.IsAbs(raw) || strings.HasPrefix(raw, "~") {
		return "", fmt.Errorf("%s %q must be a relative path inside the project directory", field, relDir)
	}
	absProj, err := filepath.Abs(projectDir)
	if err != nil {
		return "", fmt.Errorf("resolve project directory: %w", err)
	}
	target := filepath.Clean(filepath.Join(absProj, filepath.FromSlash(raw)))
	rel, err := filepath.Rel(absProj, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%s %q escapes the project directory", field, relDir)
	}
	return target, nil
}

// discoverBlendExports finds .blend sources under projectDir/sourceDir (falling
// back to top-level *.blend files in projectDir) and maps each to a deterministic
// .glb target under projectDir/outputDir.
func discoverBlendExports(projectDir, sourceDir, outputDir string) ([]blenderExportTarget, error) {
	expandedProj := expandHome(strings.TrimSpace(projectDir))
	if expandedProj == "" {
		return nil, errors.New("no active project directory selected")
	}
	srcRoot, err := resolveContainedSubdir(expandedProj, sourceDir, "art", "sourceDir")
	if err != nil {
		return nil, err
	}
	outRoot, err := resolveContainedSubdir(expandedProj, outputDir, filepath.Join("resources", "models"), "outputDir")
	if err != nil {
		return nil, err
	}
	absProj, err := filepath.Abs(expandedProj)
	if err != nil {
		return nil, fmt.Errorf("resolve project directory: %w", err)
	}

	var targets []blenderExportTarget
	if info, err := os.Stat(srcRoot); err == nil && info.IsDir() {
		_ = filepath.WalkDir(srcRoot, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			name := d.Name()
			if d.IsDir() {
				if path != srcRoot && (strings.HasPrefix(name, ".") || strings.EqualFold(name, "resources")) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.EqualFold(filepath.Ext(name), ".blend") {
				return nil
			}
			rel, relErr := filepath.Rel(srcRoot, path)
			if relErr != nil {
				return nil
			}
			glbRel := strings.TrimSuffix(rel, filepath.Ext(rel)) + ".glb"
			projRel, _ := filepath.Rel(absProj, path)
			targets = append(targets, blenderExportTarget{
				blendPath: filepath.Clean(path),
				outputGLB: filepath.Clean(filepath.Join(outRoot, glbRel)),
				relSource: filepath.ToSlash(projRel),
			})
			return nil
		})
	}

	if len(targets) == 0 {
		entries, err := os.ReadDir(absProj)
		if err == nil {
			for _, ent := range entries {
				if ent.IsDir() || !strings.EqualFold(filepath.Ext(ent.Name()), ".blend") {
					continue
				}
				full := filepath.Join(absProj, ent.Name())
				stem := strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name()))
				targets = append(targets, blenderExportTarget{
					blendPath: filepath.Clean(full),
					outputGLB: filepath.Clean(filepath.Join(outRoot, stem+".glb")),
					relSource: ent.Name(),
				})
			}
		}
	}

	if len(targets) == 0 {
		displaySrc := strings.TrimSpace(sourceDir)
		if displaySrc == "" {
			displaySrc = "art"
		}
		return nil, fmt.Errorf("no .blend files found under %q or project root", displaySrc)
	}
	slices.SortFunc(targets, func(a, b blenderExportTarget) int {
		return strings.Compare(a.relSource, b.relSource)
	})
	return targets, nil
}

// runKilnBlenderSync exports the project's .blend files via
// `blender --background <file.blend> --python <export_glb.py> -- --output <out.glb> ...`
// and runs `game check` afterward.
func (l *Launcher) runKilnBlenderSync(proj Project) {
	const pluginID = "kiln-blender-sync"
	label := l.tr("Blender 资产同步", "Blender asset sync")

	bin := expandHome(strings.TrimSpace(l.PluginSetting(pluginID, "blenderBin")))
	if bin == "" {
		bin = "blender"
	}
	scriptSetting := l.PluginSetting(pluginID, "exportScript")
	sourceDir := l.PluginSetting(pluginID, "sourceDir")
	outputDir := l.PluginSetting(pluginID, "outputDir")
	emitMaterialYAML := strings.EqualFold(strings.TrimSpace(l.PluginSetting(pluginID, "materialYAML")), "true")
	emitImportYAML := strings.EqualFold(strings.TrimSpace(l.PluginSetting(pluginID, "importYAML")), "true")

	l.mu.Lock()
	runCmd := l.hooks.RunCommand
	runGame := l.hooks.RunGameTool
	repoDir := l.repoDir
	l.showLog = true
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	projDir := expandHome(strings.TrimSpace(proj.Path))

	l.runAsync(func() {
		scriptPath, err := locateBlenderExportScript(projDir, repoDir, scriptSetting)
		if err != nil {
			l.AppendLog(LogError, fmt.Sprintf("[%s] %v", pluginID, err))
			l.Flash(fmt.Sprintf(l.tr("%s 失败：%v", "%s failed: %v"), label, err))
			return
		}
		targets, err := discoverBlendExports(projDir, sourceDir, outputDir)
		if err != nil {
			l.AppendLog(LogError, fmt.Sprintf("[%s] %v", pluginID, err))
			l.Flash(fmt.Sprintf(l.tr("%s 失败：%v", "%s failed: %v"), label, err))
			return
		}
		if runCmd == nil {
			l.AppendLog(LogError, fmt.Sprintf("[%s] blender execution unavailable on this platform", pluginID))
			l.Flash(label + l.tr("：当前平台不支持执行 Blender 命令", ": blender execution unavailable"))
			return
		}
		if runGame == nil {
			l.AppendLog(LogError, fmt.Sprintf("[%s] game CLI unavailable on this platform", pluginID))
			l.Flash(label + l.tr("：当前平台不支持 game CLI", ": game CLI unavailable"))
			return
		}

		for _, target := range targets {
			args := []string{
				"--background",
				target.blendPath,
				"--python",
				scriptPath,
				"--",
				"--output",
				target.outputGLB,
			}
			if emitMaterialYAML {
				args = append(args, "--material-yaml")
			}
			if emitImportYAML {
				args = append(args, "--import-yaml")
			}
			l.AppendLog(LogInfo, fmt.Sprintf("[%s] $ %s %s", pluginID, bin, strings.Join(args, " ")))
			if err := runCmd(projDir, bin, args, l.AppendLog); err != nil {
				l.AppendLog(LogError, fmt.Sprintf("[%s] %s export failed for %s: %v", pluginID, bin, target.relSource, err))
				l.Flash(fmt.Sprintf(l.tr("%s 失败：%v", "%s failed: %v"), label, err))
				return
			}
		}

		l.AppendLog(LogInfo, fmt.Sprintf("[%s] $ game check", pluginID))
		if err := runGame(projDir, []string{"check"}, l.AppendLog); err != nil {
			l.AppendLog(LogError, fmt.Sprintf("[%s] game check failed: %v", pluginID, err))
			l.Flash(fmt.Sprintf(l.tr("%s 失败：%v", "%s failed: %v"), label, err))
			return
		}

		l.AppendLog(LogSuccess, fmt.Sprintf("[%s] exported %d .blend file(s) and passed game check", pluginID, len(targets)))
		l.Flash(label + l.tr(" 完成", " succeeded"))
	})
}
