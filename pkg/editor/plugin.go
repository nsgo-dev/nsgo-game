package editor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/internal/semver"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

const engineModulePath = "github.com/nsgo-dev/nsgo-game"

var (
	// ErrPluginAPIMismatch is returned by Editor.RegisterPlugin when a Plugin's API does not equal gameplugin.APIVersion.
	ErrPluginAPIMismatch = errors.New("editor: unsupported plugin API version")
	// ErrPluginEngineUnsatisfied is returned by Editor.RegisterPlugin when the linked github.com/nsgo-dev/nsgo-game version does not satisfy Plugin.Engine.
	ErrPluginEngineUnsatisfied = errors.New("editor: plugin engine constraint unsatisfied")
)

// EventKind identifies a lifecycle event delivered to an active editor plugin's Events callback.
type EventKind string

const (
	// EventProjectOpened is delivered after OpenProject or OpenProjectScene opens a project.
	EventProjectOpened EventKind = "project_opened"
	// EventSceneOpened is delivered after a scene is opened or switched to; Event.Scene holds its project-relative path when inside the open project.
	EventSceneOpened EventKind = "scene_opened"
	// EventSceneSaved is delivered after a scene is saved; Event.Scene holds its project-relative path when inside the open project.
	EventSceneSaved EventKind = "scene_saved"
	// EventSelectionChanged is delivered after the scene's object selection changes.
	EventSelectionChanged EventKind = "selection_changed"
	// EventPlayStarted is delivered after Play mode starts.
	EventPlayStarted EventKind = "play_started"
	// EventPlayStopped is delivered after Play mode stops and restores the pre-play scene.
	EventPlayStopped EventKind = "play_stopped"
	// EventProjectEdited is delivered after an edit to the open project (game.yaml) is applied, undone, or redone.
	EventProjectEdited EventKind = "project_edited"
)

// String returns the event kind's canonical name.
func (k EventKind) String() string { return string(k) }

// Event is an editor lifecycle notification delivered on the editor goroutine to active plugins' Events callbacks.
type Event struct {
	// Kind identifies which editor lifecycle event occurred.
	Kind EventKind
	// Scene is the project-relative scene path for EventSceneOpened and EventSceneSaved, and empty for other event kinds.
	Scene string
}

// PluginProblemKind classifies why a plugin listed by the open project cannot run.
type PluginProblemKind string

const (
	// PluginProblemMissing reports a plugin the open project lists that no plugin registered with this editor binary provides.
	PluginProblemMissing PluginProblemKind = "missing"
	// PluginProblemAPIMismatch reports a plugin whose API version does not match gameplugin.APIVersion.
	PluginProblemAPIMismatch PluginProblemKind = "api_mismatch"
	// PluginProblemEngineUnsatisfied reports a plugin whose Engine constraint is not satisfied by the linked github.com/nsgo-dev/nsgo-game version.
	PluginProblemEngineUnsatisfied PluginProblemKind = "engine_unsatisfied"
	// PluginProblemExtensionConflict reports a plugin whose asset importer or preview claims an extension already claimed by an earlier enabled plugin.
	PluginProblemExtensionConflict PluginProblemKind = "extension_conflict"
)

// String returns the problem kind's canonical name.
func (k PluginProblemKind) String() string { return string(k) }

// PluginProblem describes one compatibility or availability problem reported by Editor.PluginProblems for a plugin listed by the open project.
type PluginProblem struct {
	// Name is the plugin's name as listed in game.yaml.
	Name string
	// Module is the plugin's Go module path, when known.
	Module string
	// Kind classifies the problem: PluginProblemMissing, PluginProblemAPIMismatch, PluginProblemEngineUnsatisfied, or PluginProblemExtensionConflict.
	Kind PluginProblemKind
	// Detail is a human-readable explanation of the problem.
	Detail string
	// GotAPI is the plugin's declared API version when Kind is PluginProblemAPIMismatch.
	GotAPI int
	// WantAPI is gameplugin.APIVersion when Kind is PluginProblemAPIMismatch.
	WantAPI int
	// EngineConstraint is the plugin's declared Engine constraint when Kind is PluginProblemEngineUnsatisfied.
	EngineConstraint string
	// EngineVersion is the linked github.com/nsgo-dev/nsgo-game version when Kind is PluginProblemEngineUnsatisfied.
	EngineVersion string
	// ConflictExtension is the file extension claimed by two enabled plugins when Kind is PluginProblemExtensionConflict.
	ConflictExtension string
	// ConflictWith is the earlier enabled plugin that already claimed ConflictExtension when Kind is PluginProblemExtensionConflict.
	ConflictWith string
}

// String formats p as a readable diagnostic naming the plugin and why it cannot run.
func (p PluginProblem) String() string {
	if p.Detail != "" {
		return p.Name + ": " + p.Detail
	}
	return fmt.Sprintf("%s (%s)", p.Name, p.Kind)
}

// Plugin extends the scene editor with panels, component inspectors and viewport tools. Go has no portable way to load code at run time, so a plugin is Go code built into the editor binary: the binary registers it with Editor.RegisterPlugin, and a project turns it on by naming it under plugins: in its game.yaml (project.Plugin). A registered plugin the open project does not name stays off.
//
// A plugin changes the scene only through the editor's methods, such as SetComponentField and MoveObject, or by executing its own Command on Editor.History, so every edit it makes can be undone.
//
// There is deliberately no Version field: a plugin's version comes from go.mod and is read from runtime/debug.ReadBuildInfo via Editor.PluginVersion.
type Plugin struct {
	// Name identifies the plugin in game.yaml; it is unique among the editor's plugins and has no spaces or control characters.
	Name string
	// Module is the plugin's Go module path, such as "example.com/healthkit", matching go.mod and game.yaml plugins[].module when set.
	Module string
	// API is the plugin API version (gameplugin.APIVersion) the plugin was written against; RegisterPlugin refuses any value other than gameplugin.APIVersion.
	API int
	// Engine is an optional semantic version constraint on github.com/nsgo-dev/nsgo-game, such as ">=0.4.0 <0.5.0". RegisterPlugin checks it against the linked engine version (a "(devel)" build skips the check with a status note).
	Engine string
	// Panels are docked around the viewport while the plugin is on.
	Panels []Panel
	// Inspectors replace the inspector's generic fields of the components they name.
	Inspectors []Inspector
	// FieldDrawers replace the control of individual component fields and connection handler parameters whose sceneformat.Field.Editor hint matches their Name while the plugin is on. A whole-component Inspector still wins over per-field drawers for its component.
	FieldDrawers []FieldDrawer
	// Tools are added to the 2D and/or 3D viewport's tool bar according to which hooks they set.
	Tools []PluginTool
	// Gizmos3D register 3D viewport handles and drag editors per component type while the plugin is on.
	Gizmos3D []ComponentGizmo3D
	// Overlays are custom 2D viewport overlays added to the Overlays popover and editormcp's viewport_image tool while the plugin is on.
	Overlays []ViewportOverlay
	// Commands are added to the editor's command registry, desktop menu bar, command palette, and keyboard shortcuts while the plugin is on.
	Commands []PluginCommand
	// Importers add custom asset importers (with typed import inspector settings) while the plugin is on.
	Importers []AssetImporter
	// Previews add custom asset thumbnail renderers while the plugin is on.
	Previews []AssetPreview
	// ContextActions are added to object, component, file, and layer context menus and exposed as MCP tools ("plugin.<plugin>.<id>") while the plugin is on.
	ContextActions []ContextAction
	// AgentTools are added to the editor's MCP server (and automation registry) while the plugin is on, served as "plugin.<plugin>.<name>".
	AgentTools []AgentTool
	// Settings, when set, declares the plugin's per-project settings, stored on its plugins: entry in game.yaml and edited on a page of its own in Project Settings.
	Settings *PluginSettings
	// Catalog optionally supplies localized strings for this plugin (for example English and Simplified Chinese) resolved in the editor's active language via Editor.PluginT, Editor.PluginPlural, and panel/tool/command TitleKey/LabelKey fields.
	Catalog *l10n.Catalog
	// LocaleYAML optionally supplies versioned l10n YAML string table documents (such as embedded locales/*.yaml files) merged into the plugin's localization catalog at RegisterPlugin time.
	LocaleYAML [][]byte
	// OnEnable is called on the editor goroutine when the plugin turns on (when a project listing it opens, when SetPluginEnabled or Undo/Redo turns it on, or when RegisterPlugin registers a plugin already listed by the open project). Returning a non-nil error turns the plugin off for the session without modifying game.yaml and reports the error.
	OnEnable func(ed *Editor) error
	// OnDisable is called on the editor goroutine when the plugin turns off (when SetPluginEnabled or Undo/Redo turns it off, when another project opens or the project closes, or when the editor shuts down).
	OnDisable func(ed *Editor)
	// Events is called on the editor goroutine after an editor lifecycle event occurs while the plugin is on. It must not block.
	Events func(ed *Editor, ev Event)
	// BuildHooks run before and after release builds while the plugin is on: on the Build and Release screen and in game release, which runs them through the project's editor command.
	BuildHooks BuildHooks
	// Script marks a script plugin loaded from the project's editor/plugins/ directory rather than a compiled Go module; SetPluginEnabled omits module in game.yaml for it.
	Script bool
	// RequireConsent makes the editor ask the user to approve Capabilities before enabling this plugin, recording consent in per-user editor settings rather than game.yaml.
	RequireConsent bool
	// Capabilities lists the host capabilities this script plugin requests, shown in the consent dialog when RequireConsent is set.
	Capabilities []PluginCapability
	// OnConsent is called on the editor goroutine immediately after the user approves Capabilities, allowing a script plugin host to load the script and replace its contributions.
	OnConsent func(ed *Editor) error

	catalog       *l10n.Catalog
	settingsTypes *sceneformat.ComponentRegistry
}

// PluginCapability describes one host capability a script plugin requests in mod.yaml, shown in the consent prompt before the plugin runs.
type PluginCapability struct {
	// Name is the capability identifier, such as "editor.panel" or "scene.edit".
	Name string
	// Doc explains what the capability lets the plugin do.
	Doc string
}

func (p *Plugin) capabilityNames() []string {
	if p == nil || len(p.Capabilities) == 0 {
		return nil
	}
	names := make([]string, len(p.Capabilities))
	for i, c := range p.Capabilities {
		names[i] = c.Name
	}
	return names
}

// Dock is where a plugin's Panel sits in the editor window.
type Dock int

const (
	// DockLeft places the panel in a column between the asset browser and the viewport.
	DockLeft Dock = iota
	// DockRight places the panel in a column after the inspector.
	DockRight
	// DockBottom places the panel in a row below the viewport, above the animation panel.
	DockBottom
)

// String returns the dock's name: "left", "right" or "bottom".
func (d Dock) String() string {
	switch d {
	case DockLeft:
		return "left"
	case DockRight:
		return "right"
	case DockBottom:
		return "bottom"
	default:
		return fmt.Sprintf("Dock(%d)", int(d))
	}
}

// Panel is a view a plugin docks in the editor window.
type Panel struct {
	// ID identifies the panel within its plugin and has no control characters. The panel's container has the test ID "plugin-panel-<plugin>-<id>"; as the parts are joined with '-', a plugin whose name or IDs contain '-' can share a test ID with another, so name plugins that are used together so that their test IDs differ.
	ID string
	// Title is shown above the panel.
	Title string
	// TitleKey is an optional localization key in the plugin's catalog used in place of Title when present.
	TitleKey string
	// Dock is where the panel sits.
	Dock Dock
	// View builds the panel's content once when the panel appears; the panel stays mounted, keeping its scope and state, while its plugin is on, whatever other panels come and go in its dock. It reads rev, which changes on every editor state change, inside reactive functions to follow the editor's state, as the editor's own panels do.
	View func(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node
}

// Inspector draws the inspector's section for one component type in place of its generic fields.
type Inspector struct {
	// Component is the component type name the inspector draws, as it is keyed under an object's components, with no control characters; its container has the test ID "inspector-plugin-<plugin>-<component>", which can collide as Panel.ID's can.
	Component string
	// View builds the section's controls for the object objectID once when the inspector shows it, below the component's title. It reads rev inside reactive functions to follow the editor's state, and edits the component through Editor.SetComponentField; Editor.ComponentField reads a field with its registered default. As the generic fields do, its controls should be disabled while Editor.Playing reports true, and an edit the editor refuses should be shown with Editor.Report rather than dropped.
	View func(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], objectID string) core.Node
}

// FieldDrawer draws the control for one registered component field or connection handler parameter whose sceneformat.Field.Editor hint names it ("name" or "name:arg"). The generic inspector row keeps the field's label, tooltip from Doc, override marker, revert button, and filter matching; the drawer replaces only the control.
type FieldDrawer struct {
	// Name is the hint name this drawer serves. Built-in drawers have bare names ("multiline", "color", "angle", "asset", "object"); plugin drawers must be prefixed with "<plugin>.<name>" and have no spaces, control characters, or ':'.
	Name string
	// Kinds lists the sceneformat.FieldKind values this drawer accepts. RegisterPlugin refuses an empty or invalid list; at lookup time a field whose kind is not in Kinds falls back to the default control and reports a problem.
	Kinds []sceneformat.FieldKind
	// View builds the field's control once when the inspector mounts the row. It reads rev or f.Get inside reactive functions to follow edits, respects f.Disabled, and commits changes through f.Set.
	View func(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], f FieldRef) core.Node
}

// FieldRef passes the field schema, optional hint argument, and reactive read/write callbacks to a FieldDrawer.View.
type FieldRef struct {
	// ObjectID and Component identify the target object and component being edited. For a connection handler parameter, ObjectID is the connection target and Component is the handler's component name.
	ObjectID, Component string
	// Field is the registered schema of the field or handler parameter.
	Field sceneformat.Field
	// Arg is the optional text after ':' in Field.Editor (empty when the hint has no ':').
	Arg string
	// Disabled reports whether the control should be disabled (for example while playing or editing a locked/read-only object).
	Disabled func() bool
	// Get reads the current value of the field, falling back to Field.Default when unset.
	Get func() any
	// Set writes a new value for the field: in the component inspector through SetComponentField as one undo step, and in the connections inspector into the connection form's parameter draft.
	Set func(any)

	testID     string
	label      string
	commitLive bool
}

// PluginTool is a 2D and/or 3D viewport tool a plugin adds. While it is the active tool (Editor.SetPluginTool),
// in 2D a press calls Press, drags call OnDragBegin/OnDragMove/OnDragEnd/OnDragCancel, pointer motion calls OnHover,
// and Draw draws over the scene in edit mode; in 3D a press calls Press3D with the camera's pick ray, drags call
// OnDragBegin3D/OnDragMove3D/OnDragEnd3D/OnDragCancel3D, pointer motion calls OnHover3D, and Draw3D draws over the
// 3D view with the camera's Projection3D.
type PluginTool struct {
	// ID identifies the tool within its plugin and has no control characters; its tool bar button has the test ID "tool-<plugin>-<id>", which can collide as Panel.ID's can.
	ID string
	// Label is the tool's button text and its name in the status bar.
	Label string
	// LabelKey is an optional localization key in the plugin's catalog used in place of Label when present.
	LabelKey string
	// Press, when set, handles a press at canvas coordinates (x, y), which go through the editor's 2D view (View2D) rather than the scene camera: Editor.CanvasToWorld converts them to world coordinates for a world-space layer, and Editor.CanvasToScreen to the scene's screen coordinates for a screen-space layer. It is not called while playing. At least one of Press, OnDragBegin, Press3D, or OnDragBegin3D must be set.
	Press func(ed *Editor, x, y float32)
	// Draw, when set, draws over the scene in canvas coordinates while the tool is active and the editor is not playing. Canvas coordinates follow the 2D view: Editor.WorldToCanvas places a world point and Editor.ScreenToCanvas a screen-space layer's point.
	Draw func(ed *Editor, d *core.Drawing)
	// OnDragBegin, when set, is called when a primary drag begins at canvas coordinates (x, y) while the tool is active in 2D edit mode. Returning true claims the drag so subsequent motion calls OnDragMove and release calls OnDragEnd (or OnDragCancel if cancelled).
	OnDragBegin func(ed *Editor, x, y float32) bool
	// OnDragMove, when set, is called as a claimed drag moves to canvas coordinates (x, y).
	OnDragMove func(ed *Editor, x, y float32)
	// OnDragEnd, when set, is called when a claimed drag finishes at canvas coordinates (x, y).
	OnDragEnd func(ed *Editor, x, y float32)
	// OnDragCancel, when set, is called when a claimed drag is cancelled by Escape, a cancelled gesture, a second finger, Play, Undo/Redo, Save, or changing tools, view mode or scene.
	OnDragCancel func(ed *Editor)
	// OnHover, when set, is called as the pointer moves across the 2D viewport at canvas coordinates (x, y) while the tool is active in edit mode, and with active=false when the pointer leaves the viewport or the tool becomes inactive.
	OnHover func(ed *Editor, x, y float32, active bool)
	// Press3D, when set, handles a press in the 3D viewport with the world-space pick ray from the editor's 3D camera. Not called while playing.
	Press3D func(ed *Editor, ray math3d.Ray)
	// Draw3D, when set, draws over the 3D viewport while the tool is active in 3D edit mode using proj's camera projection and helpers.
	Draw3D func(ed *Editor, d *core.Drawing, proj Projection3D)
	// OnDragBegin3D, when set, is called when a primary drag begins in the 3D viewport with the pick ray. Returning true claims the drag so subsequent motion calls OnDragMove3D and release calls OnDragEnd3D (or OnDragCancel3D if cancelled), instead of orbiting the camera.
	OnDragBegin3D func(ed *Editor, ray math3d.Ray) bool
	// OnDragMove3D, when set, is called as a claimed 3D drag moves with the updated pick ray.
	OnDragMove3D func(ed *Editor, ray math3d.Ray)
	// OnDragEnd3D, when set, is called when a claimed 3D drag finishes with the final pick ray.
	OnDragEnd3D func(ed *Editor, ray math3d.Ray)
	// OnDragCancel3D, when set, is called when a claimed 3D drag is cancelled by Escape, a cancelled gesture, a second finger, Play, Undo/Redo, Save, or changing tools, view mode or scene.
	OnDragCancel3D func(ed *Editor)
	// OnHover3D, when set, is called as the pointer moves across the 3D viewport with the pick ray while the tool is active in 3D edit mode, and with active=false when the pointer leaves the viewport or the tool becomes inactive.
	OnHover3D func(ed *Editor, ray math3d.Ray, active bool)
}

func (t PluginTool) supports2D() bool {
	return t.Press != nil || t.OnDragBegin != nil || t.Draw != nil || t.OnHover != nil
}

func (t PluginTool) supports3D() bool {
	return t.Press3D != nil || t.OnDragBegin3D != nil || t.Draw3D != nil || t.OnHover3D != nil
}

// AgentAction classifies what a plugin's MCP tool or command tool does to the project so
// editormcp can evaluate the project's permission rules before running it.
type AgentAction string

const (
	// AgentRead reads the project or editor state and changes nothing.
	AgentRead AgentAction = "read"
	// AgentEdit changes the open project through editor commands.
	AgentEdit AgentAction = "edit"
	// AgentCreate creates new files in the open project.
	AgentCreate AgentAction = "create"
	// AgentDelete deletes files or data from the open project; tools with AgentDelete start DefaultOff in Settings › Tools.
	AgentDelete AgentAction = "delete"
	// AgentRun runs work over the project.
	AgentRun AgentAction = "run"
	// AgentCode changes Go source files in the open project.
	AgentCode AgentAction = "code"
)

// Valid reports whether a is one of the recognized AgentAction values.
func (a AgentAction) Valid() bool {
	switch a {
	case AgentRead, AgentEdit, AgentCreate, AgentDelete, AgentRun, AgentCode:
		return true
	default:
		return false
	}
}

// String returns the action's canonical name.
func (a AgentAction) String() string { return string(a) }

// AgentResult is what a plugin's AgentTool returns to the MCP client: text for the agent,
// an optional JSON-encodable structured value, and optional PNG or audio data.
type AgentResult struct {
	// Text is what the agent reads.
	Text string
	// Structured is a JSON-encodable value with what Text says, or nil.
	Structured any
	// PNG is an optional PNG image returned by the tool, or nil.
	PNG []byte
	// Audio is an optional audio payload returned by the tool, or nil.
	Audio []byte
	// AudioMIME is the MIME type of Audio; empty defaults to "audio/wav".
	AudioMIME string
}

// AgentTool is an MCP tool a plugin contributes to the editor's MCP server while the plugin is on.
// It is served under the name "plugin.<plugin>.<Name>" and governed by Settings › Tools and the
// project's permission rules; tools with Action == AgentDelete start DefaultOff.
type AgentTool struct {
	// Name is the tool's suffix within its plugin; served as "plugin.<plugin>.<Name>".
	Name string
	// Title is a short human-readable title shown in Settings › Tools and MCP tool listings.
	Title string
	// Description says what the tool does, for the agent.
	Description string
	// InputSchema is the JSON Schema of the tool's arguments, an object schema; nil takes any object.
	InputSchema json.RawMessage
	// Action classifies what the tool does (AgentRead, AgentEdit, AgentCreate, AgentDelete, AgentRun, AgentCode). Required.
	Action AgentAction
	// Run executes the tool on the editor goroutine with the call's JSON arguments. Required.
	Run func(ed *Editor, args json.RawMessage) (AgentResult, error)
}

// PluginCommand is a command a plugin adds to the editor's command registry, command palette,
// desktop menu bar, and optional keyboard shortcut.
type PluginCommand struct {
	// ID identifies the command within its plugin (registered globally as "plugin.<plugin>.<id>") and has no spaces or control characters.
	ID string
	// Label is the display name shown in the command palette and menu bar.
	Label string
	// LabelKey is an optional localization key in the plugin's catalog used in place of Label when present.
	LabelKey string
	// Description is optional explanatory text shown in the command palette.
	Description string
	// DescriptionKey is an optional localization key in the plugin's catalog used in place of Description when present.
	DescriptionKey string
	// Category groups the command in the command palette (defaults to the plugin's name when empty).
	Category string
	// CategoryKey is an optional localization key in the plugin's catalog used in place of Category when present.
	CategoryKey string
	// Keywords are extra search terms matched by the command palette.
	Keywords []string
	// Scope names the keyboard scope for shortcut conflict checks (for example ScopeGlobal, ScopeViewport, ScopeTile, ScopeViewport3D). Empty defaults to ScopeGlobal.
	Scope string
	// Shortcut is an optional NSGo key shortcut (such as "mod+shift+h" or "alt+h"). Clashing with any built-in, custom, or other registered plugin shortcut is refused at RegisterPlugin time.
	Shortcut string
	// Action, when non-empty, exposes the command as a zero-argument MCP tool named "plugin.<plugin>.<ID>"
	// with this permission action while the plugin is on (respecting Enabled). Empty means the command gets no MCP tool.
	Action AgentAction
	// Enabled, when set, reports whether the command can run right now; nil means always enabled.
	Enabled func(ed *Editor) bool
	// Run executes the command.
	Run func(ed *Editor) error
}

// ContextTarget identifies which editor context menu hosts a ContextAction.
type ContextTarget int

const (
	// TargetObject places the action in the object context menu (2D/3D viewports, keyboard menu key, and Scene Tree rows).
	TargetObject ContextTarget = iota
	// TargetComponent places the action in a component's inspector section menu (kebab button and header right-click).
	TargetComponent
	// TargetFile places the action in the Files panel row context menu.
	TargetFile
	// TargetLayer places the action in the Layers panel row context menu.
	TargetLayer
)

// Valid reports whether t is one of the recognized ContextTarget values.
func (t ContextTarget) Valid() bool {
	return t >= TargetObject && t <= TargetLayer
}

// String returns the target's canonical name: "object", "component", "file", or "layer".
func (t ContextTarget) String() string {
	switch t {
	case TargetObject:
		return "object"
	case TargetComponent:
		return "component"
	case TargetFile:
		return "file"
	case TargetLayer:
		return "layer"
	default:
		return fmt.Sprintf("ContextTarget(%d)", int(t))
	}
}

// ContextRef identifies the target passed to ContextAction.Applies and ContextAction.Run.
// Only the fields relevant to ContextAction.Target are populated:
//   - TargetObject: ObjectID, Layer
//   - TargetComponent: ObjectID, Layer, Component
//   - TargetFile: File
//   - TargetLayer: Layer
type ContextRef struct {
	ObjectID  string
	Layer     string
	Component string
	File      string
}

// ContextAction is a context-menu action contributed by a plugin while it is on.
// It appears in the menu for Target when Applies (if non-nil) returns true (with menu item test IDs
// "context-menu-plugin-<plugin>-<id>", "inspector-comp-menu-plugin-<plugin>-<id>",
// "files-ctx-plugin-<plugin>-<id>", and "layers-ctx-plugin-<plugin>-<id>"), and is also exposed
// as an MCP tool named "plugin.<plugin>.<id>" with Action's permission tier.
type ContextAction struct {
	// ID identifies the action within its plugin; unique across the plugin's commands, agent tools, and context actions; its MCP tool name is "plugin.<plugin>.<id>".
	ID string
	// Label is the display text shown in the context menu (and the MCP tool title).
	Label string
	// LabelKey is an optional localization key in the plugin's catalog used in place of Label when present.
	LabelKey string
	// Target selects which context menu hosts this action (TargetObject, TargetComponent, TargetFile, or TargetLayer).
	Target ContextTarget
	// Group optionally groups the action into a submenu with this title.
	Group string
	// GroupKey is an optional localization key in the plugin's catalog used in place of Group when present.
	GroupKey string
	// Danger styles the menu item with ui.MenuItemDanger.
	Danger bool
	// Action classifies what the action does for MCP permission evaluation and UI edit guards (AgentRead, AgentEdit, AgentCreate, AgentDelete, AgentRun, or AgentCode). Required.
	Action AgentAction
	// Applies, when set, reports whether the action applies to t; returning false omits the item from the menu and refuses MCP execution (nil means always).
	Applies func(ed *Editor, t ContextRef) bool
	// Run executes the action on the editor goroutine against t. Required.
	Run func(ed *Editor, t ContextRef) error
}

// RegisterPlugin makes p available to the editor. It is on while the open project names it under plugins: in game.yaml, or after SetPluginEnabled turns it on. RegisterPlugin refuses a name that is empty, fails manifest.ValidateName or is already registered, an invalid Module path, an API other than gameplugin.APIVersion (ErrPluginAPIMismatch), an invalid or unsatisfied Engine constraint against the linked github.com/nsgo-dev/nsgo-game version (ErrPluginEngineUnsatisfied; a "(devel)" build skips the check with a status note), a panel, inspector, tool, command, context action or agent tool without its ID/Name, title, label, component, valid Target, valid Action or function, a panel or tool ID or component name with control characters, a command or context action ID with spaces or control characters, an agent tool, context action or command with Action whose full MCP tool name ("plugin.<plugin>.<name>") is invalid or collides with another tool, an agent tool whose InputSchema is not a JSON Schema object with type "object", a panel with an unknown dock, two panels, inspectors, tools, commands, context actions or agent tools of p with the same ID/Name or component, and any command whose shortcut is invalid or clashes with an already-registered shortcut. An API mismatch or unsatisfied engine constraint is recorded so PluginProblems reports it if the open project lists p.Name. The editor keeps a copy of p's lists.
func (e *Editor) RegisterPlugin(p Plugin) error {
	if err := validatePluginName(p.Name); err != nil {
		return err
	}
	if e.plugin(p.Name) != nil {
		return fmt.Errorf("editor: plugin %q is already registered", p.Name)
	}
	engineSkipNote, err := e.preparePlugin(&p)
	if err != nil {
		return err
	}
	delete(e.pluginRegProblems, p.Name)
	e.plugins = append(e.plugins, &p)
	e.settlePlugin(p.Name, engineSkipNote, false)
	return nil
}

// ReplacePlugin swaps the contributions of the registered plugin p.Name for p's, as a script plugin does when its script reloads (pkg/editor/scriptplugin). p is checked as RegisterPlugin checks a new plugin, with the old version's panels, commands, shortcuts and tools no longer counted as taken; when p is refused, the old version stays as it was and the error is returned. Otherwise the plugin keeps its place among the registered plugins and game.yaml is not touched: an old version that was on turns off (its OnDisable runs) and p turns on in its place (its OnEnable runs), a plugin SuspendPlugin turned off for the session is tried again, and the undo history is kept.
func (e *Editor) ReplacePlugin(p Plugin) error {
	i := slices.IndexFunc(e.plugins, func(q *Plugin) bool { return q.Name == p.Name })
	if i < 0 {
		return fmt.Errorf("editor: plugin %q is not registered", p.Name)
	}
	old := e.plugins[i]
	prevProblem, hadProblem := e.pluginRegProblems[p.Name]
	e.plugins = slices.Delete(e.plugins, i, i+1)
	engineSkipNote, err := e.preparePlugin(&p)
	if err != nil {
		e.plugins = slices.Insert(e.plugins, i, old)
		if hadProblem {
			e.pluginRegProblems[p.Name] = prevProblem
		} else {
			delete(e.pluginRegProblems, p.Name)
		}
		return err
	}
	e.turnPluginOff(old)
	delete(e.sessionDisabledPlugins, p.Name)
	delete(e.pluginRegProblems, p.Name)
	e.plugins = slices.Insert(e.plugins, i, &p)
	delete(e.declinedConsentPlugins, p.Name)
	e.dropPendingPluginConsent(p.Name)
	e.settlePlugin(p.Name, engineSkipNote, true)
	return nil
}

// UnregisterPlugin removes a previously registered plugin by name, turning it off if enabled and clearing its session errors and pending consent requests. Removing an unknown name does nothing.
func (e *Editor) UnregisterPlugin(name string) {
	if e == nil || name == "" {
		return
	}
	i := slices.IndexFunc(e.plugins, func(p *Plugin) bool { return p.Name == name })
	if i < 0 {
		return
	}
	old := e.plugins[i]
	e.turnPluginOff(old)
	e.plugins = slices.Delete(e.plugins, i, i+1)
	delete(e.sessionDisabledPlugins, name)
	delete(e.pluginRegProblems, name)
	delete(e.pluginConflictProblems, name)
	delete(e.declinedConsentPlugins, name)
	e.dropPendingPluginConsent(name)
	e.dropStalePluginTool()
	e.dropStaleFocusedPluginPanel()
	e.resyncPluginDocks()
	e.notify()
}

// SuspendPlugin turns the registered plugin name off for the rest of the session because of err, as an OnEnable that fails does: game.yaml keeps listing it, PluginEnabled reports false, its OnDisable runs when it was on, and the status bar shows err. A script plugin whose script faults is suspended this way (pkg/editor/scriptplugin). ReplacePlugin, or turning the plugin off and on again in game.yaml, tries it again. A nil err or an unregistered name does nothing.
func (e *Editor) SuspendPlugin(name string, err error) {
	p := e.plugin(name)
	if p == nil || err == nil {
		return
	}
	if e.sessionDisabledPlugins == nil {
		e.sessionDisabledPlugins = make(map[string]error)
	}
	e.sessionDisabledPlugins[name] = err
	e.turnPluginOff(p)
	e.dropStalePluginTool()
	e.dropStaleFocusedPluginPanel()
	e.resyncPluginDocks()
	e.Status = fmt.Sprintf("plugin %s: %v", name, err)
	e.notify()
}

// turnPluginOff turns p off when it is on, as syncPluginLifecycle does for a plugin leaving the project's list: listeners hear of it, then its OnDisable runs.
func (e *Editor) turnPluginOff(p *Plugin) {
	if _, on := e.enabledPluginSet[p.Name]; !on {
		return
	}
	delete(e.enabledPluginSet, p.Name)
	e.enabledPlugins = slices.DeleteFunc(e.enabledPlugins, func(name string) bool { return name == p.Name })
	e.notifyPluginLifecycle(p.Name, false)
	if p.OnDisable != nil {
		p.OnDisable(e)
	}
}

// resyncPluginDocks lays the docks out again after the plugins' panels changed.
func (e *Editor) resyncPluginDocks() {
	if e.dock.initialized {
		e.dock.lastSyncKey = ""
		e.dock.rev++
		e.syncDockLayout(true)
	}
}

// settlePlugin turns the plugins on that the open project lists after the plugin name was registered or replaced, lays the docks out again and reports the outcome in the status bar.
func (e *Editor) settlePlugin(name, engineSkipNote string, replaced bool) {
	enableErrs := e.syncPluginLifecycle()
	if len(enableErrs) > 0 || replaced {
		e.dropStalePluginTool()
		e.dropStaleFocusedPluginPanel()
	}
	e.resyncPluginDocks()
	switch {
	case len(enableErrs) > 0:
		msg := strings.Join(enableErrs, "; ")
		if engineSkipNote != "" {
			msg = engineSkipNote + "; " + msg
		}
		e.Status = msg
	case e.PluginEnabled(name):
		e.Status = "Plugin " + name + " is on"
		if replaced {
			e.Status = "Plugin " + name + " reloaded"
		}
		if engineSkipNote != "" {
			e.Status += "; " + engineSkipNote
		}
	case engineSkipNote != "":
		e.Status = engineSkipNote
	}
	e.notify()
}

// preparePlugin checks p as RegisterPlugin describes, against the plugins registered other than itself, and clones its lists and builds its catalog. It returns the status note of an engine check a (devel) build skipped.
func (e *Editor) preparePlugin(p *Plugin) (string, error) {
	if p.Module != "" {
		if err := manifest.ValidateModulePath(p.Module); err != nil {
			return "", fmt.Errorf("editor: plugin %s: %w", p.Name, err)
		}
	}
	var engineConstraint semver.Constraint
	if p.Engine != "" {
		var err error
		engineConstraint, err = semver.ParseConstraint(p.Engine)
		if err != nil {
			return "", fmt.Errorf("editor: plugin %s: invalid engine constraint %q: %w", p.Name, p.Engine, err)
		}
	}
	if p.API != gameplugin.APIVersion {
		detail := fmt.Sprintf("API version %d does not match engine API %d", p.API, gameplugin.APIVersion)
		e.recordPluginProblem(PluginProblem{
			Name:    p.Name,
			Module:  p.Module,
			Kind:    PluginProblemAPIMismatch,
			Detail:  detail,
			GotAPI:  p.API,
			WantAPI: gameplugin.APIVersion,
		})
		return "", fmt.Errorf("editor: plugin %q: %w: got %d, want %d", p.Name, ErrPluginAPIMismatch, p.API, gameplugin.APIVersion)
	}
	var engineSkipNote string
	if p.Engine != "" {
		engineVer := e.engineVersion()
		if engineVer == "" || engineVer == "(devel)" {
			engineSkipNote = fmt.Sprintf("Plugin %s: skipped engine constraint %q on (devel) build", p.Name, p.Engine)
		} else {
			parsedVer, err := semver.Parse(engineVer)
			if err != nil || !engineConstraint.Check(parsedVer) {
				detail := fmt.Sprintf("engine version %s does not satisfy %q", engineVer, p.Engine)
				e.recordPluginProblem(PluginProblem{
					Name:             p.Name,
					Module:           p.Module,
					Kind:             PluginProblemEngineUnsatisfied,
					Detail:           detail,
					EngineConstraint: p.Engine,
					EngineVersion:    engineVer,
				})
				return "", fmt.Errorf("editor: plugin %q: %w: %s", p.Name, ErrPluginEngineUnsatisfied, detail)
			}
		}
	}
	if err := validatePlugin(p); err != nil {
		return "", err
	}
	ownersAll := e.registeredShortcutOwners()
	localAll := make(map[string]string)
	localByScope := make(map[string]map[string]string)
	clonedCmds := make([]PluginCommand, len(p.Commands))
	for i, c := range p.Commands {
		fullID := pluginCommandID(p.Name, c.ID)
		if e.hasRegisteredCommandID(fullID) {
			return "", fmt.Errorf("editor: plugin %s: command %q is already registered", p.Name, fullID)
		}
		norm, err := NormalizeShortcut(c.Shortcut)
		if err != nil {
			return "", fmt.Errorf("editor: plugin %s: command %q: %w", p.Name, c.ID, err)
		}
		explicitScope := strings.TrimSpace(c.Scope) != ""
		scope := normalizeCommandScope(c.Scope)
		owners := ownersAll
		if explicitScope {
			owners = e.registeredShortcutOwnersInScope(scope)
		}
		if localByScope[scope] == nil {
			localByScope[scope] = make(map[string]string)
		}
		for _, ck := range shortcutCollisionKeys(norm) {
			if existing, clash := owners[ck]; clash {
				return "", fmt.Errorf("editor: plugin %s: command %q shortcut %q clashes with command %q", p.Name, c.ID, norm, existing)
			}
			if explicitScope {
				if prev, clash := localByScope[scope][ck]; clash {
					return "", fmt.Errorf("editor: plugin %s: command %q shortcut %q clashes with command %q", p.Name, c.ID, norm, prev)
				}
			} else if prev, clash := localAll[ck]; clash {
				return "", fmt.Errorf("editor: plugin %s: command %q shortcut %q clashes with command %q", p.Name, c.ID, norm, prev)
			}
			localAll[ck] = fullID
			localByScope[scope][ck] = fullID
		}
		c.Scope = scope
		c.Shortcut = norm
		c.Keywords = slices.Clone(c.Keywords)
		clonedCmds[i] = c
	}
	p.Panels = slices.Clone(p.Panels)
	p.Inspectors = slices.Clone(p.Inspectors)
	for _, fd := range p.FieldDrawers {
		if e.hasRegisteredFieldDrawerName(fd.Name) {
			return "", fmt.Errorf("editor: plugin %s: field drawer %q is already registered", p.Name, fd.Name)
		}
	}
	clonedDrawers := make([]FieldDrawer, len(p.FieldDrawers))
	for i, fd := range p.FieldDrawers {
		fd.Kinds = slices.Clone(fd.Kinds)
		clonedDrawers[i] = fd
	}
	p.FieldDrawers = clonedDrawers
	p.Tools = slices.Clone(p.Tools)
	p.Gizmos3D = slices.Clone(p.Gizmos3D)
	e.initBuiltinOverlays()
	for _, o := range p.Overlays {
		if e.hasRegisteredOverlayID(o.ID) {
			return "", fmt.Errorf("editor: plugin %s: overlay %q is already registered", p.Name, o.ID)
		}
	}
	p.Overlays = slices.Clone(p.Overlays)
	p.Commands = clonedCmds
	for _, c := range p.Commands {
		if c.Action != "" {
			full := pluginCommandID(p.Name, c.ID)
			if e.hasRegisteredPluginAgentTool(full) {
				return "", fmt.Errorf("editor: plugin %s: agent tool %q is already registered", p.Name, full)
			}
		}
	}
	clonedAgentTools := make([]AgentTool, len(p.AgentTools))
	for i, t := range p.AgentTools {
		full := pluginAgentToolName(p.Name, t.Name)
		if e.hasRegisteredPluginAgentTool(full) {
			return "", fmt.Errorf("editor: plugin %s: agent tool %q is already registered", p.Name, full)
		}
		t.InputSchema = slices.Clone(t.InputSchema)
		clonedAgentTools[i] = t
	}
	p.AgentTools = clonedAgentTools
	for _, a := range p.ContextActions {
		full := pluginAgentToolName(p.Name, a.ID)
		if e.hasRegisteredPluginAgentTool(full) {
			return "", fmt.Errorf("editor: plugin %s: agent tool %q is already registered", p.Name, full)
		}
	}
	p.ContextActions = slices.Clone(p.ContextActions)
	where := "editor: plugin " + p.Name
	preparedImporters, err := validateAndPreparePluginImporters(p, where)
	if err != nil {
		return "", err
	}
	clonedPreviews, err := validateAndClonePluginPreviews(p, where)
	if err != nil {
		return "", err
	}
	p.Importers = preparedImporters
	p.Previews = clonedPreviews
	p.Capabilities = slices.Clone(p.Capabilities)
	cat, err := buildPluginCatalog(p)
	if err != nil {
		return "", err
	}
	p.catalog = cat
	return engineSkipNote, nil
}

func buildPluginCatalog(p *Plugin) (*l10n.Catalog, error) {
	if p.Catalog == nil && len(p.LocaleYAML) == 0 {
		return nil, nil
	}
	fallback := "en"
	if p.Catalog != nil && p.Catalog.FallbackLocale() != "" {
		fallback = p.Catalog.FallbackLocale()
	}
	cat := l10n.NewCatalog(fallback)
	if p.Catalog != nil {
		for _, loc := range p.Catalog.Locales() {
			if tbl, ok := p.Catalog.StringTable(loc); ok {
				if err := cat.ApplyStringTable(tbl); err != nil {
					return nil, fmt.Errorf("editor: plugin %s: catalog locale %q: %w", p.Name, loc, err)
				}
			}
		}
	}
	for i, data := range p.LocaleYAML {
		if err := cat.LoadYAML(data); err != nil {
			return nil, fmt.Errorf("editor: plugin %s: locale YAML %d: %w", p.Name, i, err)
		}
	}
	return cat, nil
}

func validatePlugin(p *Plugin) error {
	if err := validatePluginName(p.Name); err != nil {
		return err
	}
	where := "editor: plugin " + p.Name
	if err := validatePluginSettings(p, where); err != nil {
		return err
	}
	panels := make(map[string]struct{}, len(p.Panels))
	for i, pn := range p.Panels {
		switch {
		case pn.ID == "":
			return fmt.Errorf("%s: panel %d has no ID", where, i)
		case hasControl(pn.ID):
			return fmt.Errorf("%s: panel ID %q has control characters", where, pn.ID)
		case pn.Title == "" && pn.TitleKey == "":
			return fmt.Errorf("%s: panel %q has no title", where, pn.ID)
		case pn.View == nil:
			return fmt.Errorf("%s: panel %q has no View", where, pn.ID)
		case pn.Dock < DockLeft || pn.Dock > DockBottom:
			return fmt.Errorf("%s: panel %q has unknown dock %v", where, pn.ID, pn.Dock)
		}
		if _, dup := panels[pn.ID]; dup {
			return fmt.Errorf("%s: two panels have ID %q", where, pn.ID)
		}
		panels[pn.ID] = struct{}{}
	}
	inspectors := make(map[string]struct{}, len(p.Inspectors))
	for i, in := range p.Inspectors {
		switch {
		case in.Component == "":
			return fmt.Errorf("%s: inspector %d names no component", where, i)
		case hasControl(in.Component):
			return fmt.Errorf("%s: inspector component %q has control characters", where, in.Component)
		case in.View == nil:
			return fmt.Errorf("%s: inspector for %q has no View", where, in.Component)
		}
		if _, dup := inspectors[in.Component]; dup {
			return fmt.Errorf("%s: two inspectors draw component %q", where, in.Component)
		}
		inspectors[in.Component] = struct{}{}
	}
	drawers := make(map[string]struct{}, len(p.FieldDrawers))
	drawerPrefix := p.Name + "."
	for i, fd := range p.FieldDrawers {
		switch {
		case fd.Name == "":
			return fmt.Errorf("%s: field drawer %d has no Name", where, i)
		case strings.IndexFunc(fd.Name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == ':' }) >= 0:
			return fmt.Errorf("%s: field drawer name %q must have no spaces, control characters, or ':'", where, fd.Name)
		case !strings.HasPrefix(fd.Name, drawerPrefix) || len(fd.Name) <= len(drawerPrefix):
			return fmt.Errorf("%s: field drawer name %q must start with %q followed by a drawer name", where, fd.Name, drawerPrefix)
		case len(fd.Kinds) == 0:
			return fmt.Errorf("%s: field drawer %q must accept at least one FieldKind", where, fd.Name)
		case fd.View == nil:
			return fmt.Errorf("%s: field drawer %q has no View", where, fd.Name)
		}
		for _, k := range fd.Kinds {
			if k < sceneformat.FieldBool || k > sceneformat.FieldVec3List {
				return fmt.Errorf("%s: field drawer %q has unknown FieldKind %v", where, fd.Name, k)
			}
		}
		if _, dup := drawers[fd.Name]; dup {
			return fmt.Errorf("%s: two field drawers have name %q", where, fd.Name)
		}
		drawers[fd.Name] = struct{}{}
	}
	tools := make(map[string]struct{}, len(p.Tools))
	for i, t := range p.Tools {
		switch {
		case t.ID == "":
			return fmt.Errorf("%s: tool %d has no ID", where, i)
		case hasControl(t.ID):
			return fmt.Errorf("%s: tool ID %q has control characters", where, t.ID)
		case t.Label == "" && t.LabelKey == "":
			return fmt.Errorf("%s: tool %q has no label", where, t.ID)
		case t.Press == nil && t.OnDragBegin == nil && t.Press3D == nil && t.OnDragBegin3D == nil:
			return fmt.Errorf("%s: tool %q has no Press, OnDragBegin, Press3D or OnDragBegin3D", where, t.ID)
		}
		if _, dup := tools[t.ID]; dup {
			return fmt.Errorf("%s: two tools have ID %q", where, t.ID)
		}
		tools[t.ID] = struct{}{}
	}
	gizmos3D := make(map[string]struct{}, len(p.Gizmos3D))
	for i, g := range p.Gizmos3D {
		switch {
		case g.Component == "":
			return fmt.Errorf("%s: 3D gizmo %d names no component", where, i)
		case hasControl(g.Component):
			return fmt.Errorf("%s: 3D gizmo component %q has control characters", where, g.Component)
		case g.Handles == nil:
			return fmt.Errorf("%s: 3D gizmo for %q has no Handles", where, g.Component)
		}
		if _, dup := gizmos3D[g.Component]; dup {
			return fmt.Errorf("%s: two 3D gizmos handle component %q", where, g.Component)
		}
		gizmos3D[g.Component] = struct{}{}
	}
	overlays := make(map[string]struct{}, len(p.Overlays))
	for i := range p.Overlays {
		o := &p.Overlays[i]
		if err := validateViewportOverlay(o, where); err != nil {
			return err
		}
		if _, dup := overlays[o.ID]; dup {
			return fmt.Errorf("%s: two overlays have ID %q", where, o.ID)
		}
		overlays[o.ID] = struct{}{}
	}
	cmds := make(map[string]struct{}, len(p.Commands))
	toolNames := make(map[string]struct{}, len(p.AgentTools))
	agentTools := make(map[string]struct{}, len(p.AgentTools)+len(p.Commands)+len(p.ContextActions))
	for i, c := range p.Commands {
		switch {
		case c.ID == "":
			return fmt.Errorf("%s: command %d has no ID", where, i)
		case strings.IndexFunc(c.ID, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0:
			return fmt.Errorf("%s: command ID %q must have no spaces or control characters", where, c.ID)
		case strings.TrimSpace(c.Label) == "" && strings.TrimSpace(c.LabelKey) == "":
			return fmt.Errorf("%s: command %q has no label", where, c.ID)
		case c.Run == nil:
			return fmt.Errorf("%s: command %q has no Run", where, c.ID)
		}
		if _, dup := cmds[c.ID]; dup {
			return fmt.Errorf("%s: two commands have ID %q", where, c.ID)
		}
		cmds[c.ID] = struct{}{}
		if c.Action != "" {
			if !c.Action.Valid() {
				return fmt.Errorf("%s: command %q must specify a valid Action (read, edit, create, delete, run, or code), got %q", where, c.ID, c.Action)
			}
			full := pluginCommandID(p.Name, c.ID)
			if !validAgentToolName(c.ID) || !validAgentToolName(full) {
				return fmt.Errorf("%s: command %q with Action %q cannot form a valid tool name %q (must be 1 to 128 letters, digits, '_', '-' or '.')", where, c.ID, c.Action, full)
			}
			agentTools[full] = struct{}{}
		}
	}
	for i, t := range p.AgentTools {
		if t.Name == "" {
			return fmt.Errorf("%s: agent tool %d has no Name", where, i)
		}
		full := pluginAgentToolName(p.Name, t.Name)
		if !validAgentToolName(t.Name) || !validAgentToolName(full) {
			return fmt.Errorf("%s: agent tool %q cannot form a valid tool name %q (must be 1 to 128 letters, digits, '_', '-' or '.')", where, t.Name, full)
		}
		if !t.Action.Valid() {
			return fmt.Errorf("%s: agent tool %q must specify a valid Action (read, edit, create, delete, run, or code), got %q", where, t.Name, t.Action)
		}
		if t.Run == nil {
			return fmt.Errorf("%s: agent tool %q has no Run", where, t.Name)
		}
		if err := validateAgentToolSchema(t.InputSchema); err != nil {
			return fmt.Errorf("%s: agent tool %q: %w", where, t.Name, err)
		}
		if _, dup := agentTools[full]; dup {
			return fmt.Errorf("%s: duplicate agent tool name %q", where, full)
		}
		toolNames[t.Name] = struct{}{}
		agentTools[full] = struct{}{}
	}
	ctxActions := make(map[string]struct{}, len(p.ContextActions))
	for i, a := range p.ContextActions {
		switch {
		case a.ID == "":
			return fmt.Errorf("%s: context action %d has no ID", where, i)
		case strings.IndexFunc(a.ID, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0:
			return fmt.Errorf("%s: context action ID %q must have no spaces or control characters", where, a.ID)
		case strings.TrimSpace(a.Label) == "" && strings.TrimSpace(a.LabelKey) == "":
			return fmt.Errorf("%s: context action %q has no label", where, a.ID)
		case !a.Target.Valid():
			return fmt.Errorf("%s: context action %q has unknown target %v", where, a.ID, a.Target)
		case !a.Action.Valid():
			return fmt.Errorf("%s: context action %q must specify a valid Action (read, edit, create, delete, run, or code), got %q", where, a.ID, a.Action)
		case a.Run == nil:
			return fmt.Errorf("%s: context action %q has no Run", where, a.ID)
		}
		full := pluginAgentToolName(p.Name, a.ID)
		if !validAgentToolName(a.ID) || !validAgentToolName(full) {
			return fmt.Errorf("%s: context action %q cannot form a valid tool name %q (must be 1 to 128 letters, digits, '_', '-' or '.')", where, a.ID, full)
		}
		if _, dup := cmds[a.ID]; dup {
			return fmt.Errorf("%s: context action %q collides with command %q", where, a.ID, a.ID)
		}
		if _, dup := toolNames[a.ID]; dup {
			return fmt.Errorf("%s: context action %q collides with agent tool %q", where, a.ID, a.ID)
		}
		if _, dup := ctxActions[a.ID]; dup {
			return fmt.Errorf("%s: two context actions have ID %q", where, a.ID)
		}
		if _, dup := agentTools[full]; dup {
			return fmt.Errorf("%s: duplicate agent tool name %q", where, full)
		}
		ctxActions[a.ID] = struct{}{}
		agentTools[full] = struct{}{}
	}
	return nil
}

func pluginAgentToolName(pluginName, toolName string) string {
	return "plugin." + pluginName + "." + toolName
}

func validateAgentToolSchema(schema json.RawMessage) error {
	if len(schema) == 0 {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(schema, &obj); err != nil || obj == nil {
		return errors.New(`input schema must be a JSON Schema object with type "object"`)
	}
	var typ string
	if rawType, ok := obj["type"]; !ok || json.Unmarshal(rawType, &typ) != nil || typ != "object" {
		return errors.New(`input schema must be a JSON Schema object with type "object"`)
	}
	return nil
}

func (e *Editor) hasRegisteredPluginAgentTool(fullName string) bool {
	for _, p := range e.plugins {
		for _, t := range p.AgentTools {
			if pluginAgentToolName(p.Name, t.Name) == fullName {
				return true
			}
		}
		for _, c := range p.Commands {
			if c.Action != "" && pluginCommandID(p.Name, c.ID) == fullName {
				return true
			}
		}
		for _, a := range p.ContextActions {
			if pluginAgentToolName(p.Name, a.ID) == fullName {
				return true
			}
		}
	}
	return false
}

// hasControl reports whether s has a control character, which the memo keys of the plugin views use as their separator.
func hasControl(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}

// validatePluginName applies the rule project.Validate applies to the names under plugins:, so every registered plugin can be named there.
func validatePluginName(name string) error {
	if name == "" {
		return errors.New("editor: plugin has no name")
	}
	if err := manifest.ValidateName(name); err != nil {
		for i, r := range name {
			if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (r == '-' && i > 0) {
				continue
			}
			if r == '/' || r == '\\' {
				return fmt.Errorf("editor: plugin name %q is not a valid plugin name: %w", name, err)
			}
			return fmt.Errorf("editor: %w", err)
		}
		return nil
	}
	return nil
}

// RegisteredPlugins returns the names of the registered plugins in the order they were registered.
func (e *Editor) RegisteredPlugins() []string {
	names := make([]string, len(e.plugins))
	for i, p := range e.plugins {
		names[i] = p.Name
	}
	return names
}

// ActivePlugins returns the names of the plugins that are on: those the open project names under plugins: that are registered, in the project's order. Without a project, no plugin is on.
func (e *Editor) ActivePlugins() []string {
	var names []string
	for _, p := range e.activePlugins() {
		names = append(names, p.Name)
	}
	return names
}

// PluginVersion returns the resolved Go module version of the plugin named name from runtime/debug.ReadBuildInfo, "(devel)" for a local build or replace directive without a version, or empty when name is unknown, has no Module, or is absent from build info.
func (e *Editor) PluginVersion(name string) string {
	if e == nil || name == "" {
		return ""
	}
	var mod string
	if p := e.plugin(name); p != nil {
		mod = p.Module
	} else if prob, ok := e.pluginRegProblems[name]; ok {
		mod = prob.Module
	}
	if mod == "" && e.Project != nil {
		if entry := e.Project.FindPlugin(name); entry != nil {
			mod = entry.Module
		}
	}
	if mod == "" {
		return ""
	}
	return e.readModuleVersion(mod)
}

// PluginProblems returns every plugin listed by the open project under plugins: that cannot run, in the project's order: plugins missing from this editor binary (PluginProblemMissing), plugins whose API version does not match gameplugin.APIVersion (PluginProblemAPIMismatch), and plugins whose Engine constraint is not satisfied by the linked github.com/nsgo-dev/nsgo-game version (PluginProblemEngineUnsatisfied). Without an open project, it returns nil.
func (e *Editor) PluginProblems() []PluginProblem {
	if e == nil {
		return nil
	}
	var problems []PluginProblem
	for _, name := range e.projectPlugins() {
		if prob, ok := e.pluginConflictProblems[name]; ok {
			problems = append(problems, prob)
			continue
		}
		if e.plugin(name) != nil {
			continue
		}
		if prob, ok := e.pluginRegProblems[name]; ok {
			problems = append(problems, prob)
			continue
		}
		var mod string
		if e.Project != nil {
			if entry := e.Project.FindPlugin(name); entry != nil {
				mod = entry.Module
			}
		}
		problems = append(problems, PluginProblem{
			Name:   name,
			Module: mod,
			Kind:   PluginProblemMissing,
			Detail: "plugin is not built into this editor",
		})
	}
	return problems
}

// MissingPlugins returns the names the open project lists under plugins: that no registered plugin has, in the project's order: plugins this editor binary was built without. It is a thin wrapper over PluginProblems filtered to PluginProblemMissing.
func (e *Editor) MissingPlugins() []string {
	var names []string
	for _, prob := range e.PluginProblems() {
		if prob.Kind == PluginProblemMissing {
			names = append(names, prob.Name)
		}
	}
	return names
}

// PluginEnabled reports whether the plugin name is on (listed by the open project, registered, and not disabled for the session by an OnEnable error).
func (e *Editor) PluginEnabled(name string) bool {
	if e == nil || name == "" {
		return false
	}
	return e.activePlugin(name) != nil
}

// SetPluginEnabled turns the registered plugin name on or off for the open project by adding it to or removing it from plugins: in game.yaml, as one undoable step that SaveProject writes. A plugin turned on goes last, using its registered Module (or the project's go.mod module path when unset); turning off the last one clears plugins: without touching generated plugin files, and Undo puts it back without requiring a rebuild. It returns ErrNoProject without a project, ErrPlaying while playing, and an error for a name that is not registered when turning it on; turning off a plugin the project names but this editor lacks is allowed.
func (e *Editor) SetPluginEnabled(name string, on bool) error {
	if e.playing {
		return ErrPlaying
	}
	if e.Project == nil {
		return ErrNoProject
	}
	p := e.plugin(name)
	if on && p == nil {
		return fmt.Errorf("editor: plugin %q is not registered (registered: %s)", name, strings.Join(e.RegisteredPlugins(), ", "))
	}
	listed := slices.Contains(e.projectPlugins(), name)
	if listed == on {
		if on && p != nil && p.RequireConsent && !e.ScriptPluginConsented(name, p.capabilityNames()) {
			delete(e.declinedConsentPlugins, name)
			e.enqueuePluginConsent(p)
			e.notify()
		}
		return nil
	}
	var mod string
	if on && !p.Script {
		mod = e.resolvePluginModule(p)
	}
	if !on {
		delete(e.declinedConsentPlugins, name)
		e.dropPendingPluginConsent(name)
	} else {
		delete(e.declinedConsentPlugins, name)
	}
	label := "Turn off plugin " + name
	if on {
		label = "Turn on plugin " + name
	}
	return e.EditProject(label, func(f *project.File) {
		if on {
			f.Plugins = append(f.Plugins, project.Plugin{Name: name, Module: mod})
			return
		}
		f.Plugins = slices.DeleteFunc(f.Plugins, func(entry project.Plugin) bool { return entry.Name == name })
		if len(f.Plugins) == 0 {
			f.Plugins = nil
		}
	})
}

func (e *Editor) resolvePluginModule(p *Plugin) string {
	if p != nil && p.Module != "" {
		return p.Module
	}
	if e.ProjectPath != "" {
		if mod := readGoModModulePath(filepath.Join(filepath.Dir(e.ProjectPath), "go.mod")); mod != "" && manifest.ValidateModulePath(mod) == nil {
			return mod
		}
	}
	if e.Project != nil && manifest.ValidateModulePath(e.Project.ID) == nil {
		return e.Project.ID
	}
	return "local"
}

func readGoModModulePath(goModPath string) string {
	data, err := os.ReadFile(goModPath)
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "module "); ok {
			fields := strings.Fields(rest)
			if len(fields) > 0 {
				return strings.Trim(fields[0], `"`)
			}
		}
	}
	return ""
}

// SetPluginTool makes the tool id of the plugin that is on the active viewport tool; Tool becomes ToolPlugin. Choosing another tool with SetTool, or turning the plugin off, ends it.
func (e *Editor) SetPluginTool(plugin, id string) error {
	if e == nil {
		return fmt.Errorf("editor: nil editor")
	}
	p := e.activePlugin(plugin)
	if p == nil {
		return fmt.Errorf("editor: plugin %q is not on", plugin)
	}
	i := slices.IndexFunc(p.Tools, func(t PluginTool) bool { return t.ID == id })
	if i < 0 {
		return fmt.Errorf("editor: plugin %q has no tool %q", plugin, id)
	}
	if e.Tool == ToolPlugin && e.pluginTool == (pluginToolRef{plugin, id}) {
		return nil
	}
	e.CancelDrag2D()
	e.CancelGuideDrag2D()
	e.CancelShapeDrag2D()
	e.CancelPluginDrag2D()
	e.ClearPluginHover2D()
	e.cancelActive3DInteractions()
	e.CancelComponentGizmoDrag3D()
	e.CancelPluginDrag3D()
	e.ClearPluginHover3D()
	e.CancelCameraDrag()
	e.endTileStrokeForChange()
	e.endGridMapStrokeForChange()
	e.gridMap.tool = GridMapToolNone
	e.Tool = ToolPlugin
	e.pluginTool = pluginToolRef{plugin, id}
	e.Status = "Tool: " + p.Tools[i].Label
	e.notify()
	return nil
}

// BeginPluginDrag3D starts a drag on the active 3D plugin tool at viewport pixel (sx, sy), returning true if the tool claimed the drag via OnDragBegin3D.
func (e *Editor) BeginPluginDrag3D(sx, sy, w, h float32) bool {
	if e == nil || e.playing || e.ViewMode != ViewMode3D || e.Tool != ToolPlugin || e.pluginDrag3D || w <= 0 || h <= 0 || !isFiniteFloat32(sx) || !isFiniteFloat32(sy) {
		return false
	}
	t := e.activePluginTool()
	if t == nil || t.OnDragBegin3D == nil {
		return false
	}
	ray := e.PickRay3D(sx, sy, w, h)
	if !t.OnDragBegin3D(e, ray) {
		return false
	}
	e.pluginDrag3D = true
	e.pluginDrag3DMoved = false
	e.pluginDrag3DRef = e.pluginTool
	e.pluginDrag3DLast = math2d.Vec2{X: sx, Y: sy}
	e.pluginDrag3DW = w
	e.pluginDrag3DH = h
	e.drag3D = drag3DState{
		kind:    drag3DPlugin,
		startSX: sx,
		startSY: sy,
		lastSX:  sx,
		lastSY:  sy,
		vpW:     w,
		vpH:     h,
	}
	e.notify()
	return true
}

// UpdatePluginDrag3D delivers drag movement at viewport pixel (sx, sy) to the active plugin tool's OnDragMove3D callback as a camera pick ray.
func (e *Editor) UpdatePluginDrag3D(sx, sy float32) {
	if e == nil || !e.pluginDrag3D || !isFiniteFloat32(sx) || !isFiniteFloat32(sy) {
		return
	}
	if e.playing || e.ViewMode != ViewMode3D || e.Tool != ToolPlugin || e.pluginTool != e.pluginDrag3DRef {
		e.CancelPluginDrag3D()
		return
	}
	pos := math2d.Vec2{X: sx, Y: sy}
	if e.pluginDrag3DMoved && pos == e.pluginDrag3DLast {
		return
	}
	e.pluginDrag3DMoved = true
	e.pluginDrag3DLast = pos
	if e.drag3D.kind == drag3DPlugin {
		e.drag3D.lastSX = sx
		e.drag3D.lastSY = sy
	}
	if t := e.activePluginTool(); t != nil && t.OnDragMove3D != nil {
		t.OnDragMove3D(e, e.PickRay3D(sx, sy, e.pluginDrag3DW, e.pluginDrag3DH))
	}
}

// EndPluginDrag3D finishes an active 3D plugin tool drag at viewport pixel (sx, sy), calling OnDragEnd3D with the final pick ray.
func (e *Editor) EndPluginDrag3D(sx, sy float32) bool {
	if e == nil || !e.pluginDrag3D {
		return false
	}
	ref := e.pluginDrag3DRef
	w, h := e.pluginDrag3DW, e.pluginDrag3DH
	if !isFiniteFloat32(sx) || !isFiniteFloat32(sy) {
		sx, sy = e.pluginDrag3DLast.X, e.pluginDrag3DLast.Y
	}
	e.pluginDrag3D = false
	e.pluginDrag3DMoved = false
	e.pluginDrag3DRef = pluginToolRef{}
	if e.drag3D.kind == drag3DPlugin {
		e.drag3D = drag3DState{}
	}
	if t := e.pluginToolByRef(ref); t != nil && t.OnDragEnd3D != nil && isFiniteFloat32(sx) && isFiniteFloat32(sy) {
		t.OnDragEnd3D(e, e.PickRay3D(sx, sy, w, h))
	}
	e.notify()
	return true
}

// CancelPluginDrag3D aborts an active 3D plugin tool drag, calling OnDragCancel3D when set.
func (e *Editor) CancelPluginDrag3D() bool {
	if e == nil || !e.pluginDrag3D {
		return false
	}
	ref := e.pluginDrag3DRef
	e.pluginDrag3D = false
	e.pluginDrag3DMoved = false
	e.pluginDrag3DRef = pluginToolRef{}
	if e.drag3D.kind == drag3DPlugin {
		e.drag3D = drag3DState{}
	}
	if t := e.pluginToolByRef(ref); t != nil && t.OnDragCancel3D != nil {
		t.OnDragCancel3D(e)
	}
	e.notify()
	return true
}

// PluginDragging3D reports whether a plugin tool currently owns a 3D viewport drag.
func (e *Editor) PluginDragging3D() bool {
	return e != nil && e.pluginDrag3D
}

// SetPluginHover3D notifies the active plugin tool's OnHover3D callback of pointer motion at viewport pixel (sx, sy) in 3D edit mode.
func (e *Editor) SetPluginHover3D(sx, sy, w, h float32) {
	if e == nil || e.playing || e.ViewMode != ViewMode3D || e.Tool != ToolPlugin || w <= 0 || h <= 0 || !isFiniteFloat32(sx) || !isFiniteFloat32(sy) {
		return
	}
	t := e.activePluginTool()
	if t == nil || t.OnHover3D == nil {
		return
	}
	ray := e.PickRay3D(sx, sy, w, h)
	e.pluginHover3DActive = true
	e.pluginHover3DRef = e.pluginTool
	e.pluginHover3DRay = ray
	t.OnHover3D(e, ray, true)
}

// ClearPluginHover3D notifies the hovered 3D plugin tool's OnHover3D callback with active=false when the pointer leaves the viewport or the tool changes.
func (e *Editor) ClearPluginHover3D() {
	if e == nil || !e.pluginHover3DActive {
		return
	}
	ref := e.pluginHover3DRef
	ray := e.pluginHover3DRay
	e.pluginHover3DActive = false
	e.pluginHover3DRef = pluginToolRef{}
	if t := e.pluginToolByRef(ref); t != nil && t.OnHover3D != nil {
		t.OnHover3D(e, ray, false)
	}
}

// BeginPluginDrag2D starts a drag on the active plugin tool at canvas coordinates (x, y), returning true if the tool claimed the drag via OnDragBegin.
func (e *Editor) BeginPluginDrag2D(x, y float32) bool {
	if e == nil || e.playing || e.ViewMode != ViewMode2D || e.Tool != ToolPlugin || e.pluginDrag || !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return false
	}
	t := e.activePluginTool()
	if t == nil || t.OnDragBegin == nil {
		return false
	}
	if !t.OnDragBegin(e, x, y) {
		return false
	}
	e.pluginDrag = true
	e.pluginDragMoved = false
	e.pluginDragRef = e.pluginTool
	e.pluginDragLast = math2d.Vec2{X: x, Y: y}
	e.notify()
	return true
}

// UpdatePluginDrag2D delivers drag movement at canvas coordinates (x, y) to the active plugin tool's OnDragMove callback.
func (e *Editor) UpdatePluginDrag2D(x, y float32) {
	if e == nil || !e.pluginDrag || !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return
	}
	if e.playing || e.ViewMode != ViewMode2D || e.Tool != ToolPlugin || e.pluginTool != e.pluginDragRef {
		e.CancelPluginDrag2D()
		return
	}
	pos := math2d.Vec2{X: x, Y: y}
	if e.pluginDragMoved && pos == e.pluginDragLast {
		return
	}
	e.pluginDragMoved = true
	e.pluginDragLast = pos
	if t := e.activePluginTool(); t != nil && t.OnDragMove != nil {
		t.OnDragMove(e, x, y)
	}
}

// EndPluginDrag2D finishes an active plugin tool drag at canvas coordinates (x, y), calling OnDragEnd.
func (e *Editor) EndPluginDrag2D(x, y float32) bool {
	if e == nil || !e.pluginDrag {
		return false
	}
	ref := e.pluginDragRef
	e.pluginDrag = false
	e.pluginDragMoved = false
	e.pluginDragRef = pluginToolRef{}
	if t := e.pluginToolByRef(ref); t != nil && t.OnDragEnd != nil {
		t.OnDragEnd(e, x, y)
	}
	e.notify()
	return true
}

// CancelPluginDrag2D aborts an active plugin tool drag, calling OnDragCancel when set.
func (e *Editor) CancelPluginDrag2D() bool {
	if e == nil || !e.pluginDrag {
		return false
	}
	ref := e.pluginDragRef
	e.pluginDrag = false
	e.pluginDragMoved = false
	e.pluginDragRef = pluginToolRef{}
	if t := e.pluginToolByRef(ref); t != nil && t.OnDragCancel != nil {
		t.OnDragCancel(e)
	}
	e.notify()
	return true
}

// PluginDragging2D reports whether a plugin tool currently owns a 2D viewport drag.
func (e *Editor) PluginDragging2D() bool {
	return e != nil && e.pluginDrag
}

// SetPluginHover2D notifies the active plugin tool's OnHover callback of pointer motion at canvas coordinates (x, y) in 2D edit mode.
func (e *Editor) SetPluginHover2D(x, y float32) {
	if e == nil || e.playing || e.ViewMode != ViewMode2D || e.Tool != ToolPlugin || !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return
	}
	t := e.activePluginTool()
	if t == nil || t.OnHover == nil {
		return
	}
	e.pluginHoverActive = true
	e.pluginHoverRef = e.pluginTool
	e.pluginHoverPos = math2d.Vec2{X: x, Y: y}
	t.OnHover(e, x, y, true)
}

// ClearPluginHover2D notifies the hovered plugin tool's OnHover callback with active=false when the pointer leaves the viewport or the tool changes.
func (e *Editor) ClearPluginHover2D() {
	if e == nil || !e.pluginHoverActive {
		return
	}
	ref := e.pluginHoverRef
	pos := e.pluginHoverPos
	e.pluginHoverActive = false
	e.pluginHoverRef = pluginToolRef{}
	if t := e.pluginToolByRef(ref); t != nil && t.OnHover != nil {
		t.OnHover(e, pos.X, pos.Y, false)
	}
}

func (e *Editor) pluginToolByRef(ref pluginToolRef) *PluginTool {
	p := e.plugin(ref.plugin)
	if p == nil {
		return nil
	}
	for i := range p.Tools {
		if p.Tools[i].ID == ref.id {
			return &p.Tools[i]
		}
	}
	return nil
}

// PluginTool returns the plugin and ID of the active plugin tool, and false when the active tool is not a plugin's.
func (e *Editor) PluginTool() (plugin, id string, ok bool) {
	if e.activePluginTool() == nil {
		return "", "", false
	}
	return e.pluginTool.plugin, e.pluginTool.id, true
}

// ComponentField returns the value of field in the component on objectID: the value the scene sets, or else the field's registered default when a component registry is set (SetComponentRegistry). It returns false when the object does not exist, when the object has no such component, or when the field is neither set nor registered.
func (e *Editor) ComponentField(objectID, component, field string) (any, bool) {
	obj, _ := e.FindResolvedObject(objectID)
	if obj == nil {
		return nil, false
	}
	c, ok := obj.Components[component]
	if !ok {
		return nil, false
	}
	if m, ok := c.(map[string]any); ok {
		if v, ok := m[field]; ok {
			return v, true
		}
	}
	if t, ok := e.lookupComponentType(component); ok {
		if f, ok := t.Field(field); ok {
			return f.Default, true
		}
	}
	return nil, false
}

// Report shows err in the status bar as the editor's own panels show an edit it refuses, so a plugin's control does not drop the error silently; a nil err does nothing.
func (e *Editor) Report(err error) {
	e.report(err)
}

// pluginToolRef names a plugin's tool.
type pluginToolRef struct{ plugin, id string }

// panelRef names a plugin's panel; it keys the panels of a dock.
type panelRef struct{ plugin, id string }

func (e *Editor) plugin(name string) *Plugin {
	for _, p := range e.plugins {
		if p.Name == name {
			return p
		}
	}
	return nil
}

func (e *Editor) projectPlugins() []string {
	if e.Project == nil || len(e.Project.Plugins) == 0 {
		return nil
	}
	names := make([]string, len(e.Project.Plugins))
	for i, p := range e.Project.Plugins {
		names[i] = p.Name
	}
	return names
}

func (e *Editor) readModuleVersion(modulePath string) string {
	if e != nil && e.moduleVersionFn != nil {
		return e.moduleVersionFn(modulePath)
	}
	return gameplugin.ModuleVersion(modulePath)
}

func (e *Editor) engineVersion() string {
	return e.readModuleVersion(engineModulePath)
}

func (e *Editor) recordPluginProblem(prob PluginProblem) {
	if e == nil || prob.Name == "" {
		return
	}
	if e.pluginRegProblems == nil {
		e.pluginRegProblems = make(map[string]PluginProblem)
	}
	e.pluginRegProblems[prob.Name] = prob
}

func (e *Editor) nonMissingPluginProblems() []PluginProblem {
	var out []PluginProblem
	for _, prob := range e.PluginProblems() {
		if prob.Kind != PluginProblemMissing {
			out = append(out, prob)
		}
	}
	return out
}

func formatPluginProblems(probs []PluginProblem) string {
	parts := make([]string, len(probs))
	for i, p := range probs {
		parts[i] = p.String()
	}
	return strings.Join(parts, "; ")
}

func (e *Editor) isPluginSessionDisabled(name string) bool {
	if e == nil || len(e.sessionDisabledPlugins) == 0 {
		return false
	}
	_, ok := e.sessionDisabledPlugins[name]
	return ok
}

func (e *Editor) isPluginConflicted(name string) bool {
	if e == nil || len(e.pluginConflictProblems) == 0 {
		return false
	}
	_, ok := e.pluginConflictProblems[name]
	return ok
}

// activePlugins returns the plugins that are on, in the project's order.
func (e *Editor) activePlugins() []*Plugin {
	var out []*Plugin
	for _, name := range e.projectPlugins() {
		if e.isPluginSessionDisabled(name) || e.isPluginConflicted(name) {
			continue
		}
		if p := e.plugin(name); p != nil {
			if p.RequireConsent && !e.ScriptPluginConsented(p.Name, p.capabilityNames()) {
				continue
			}
			out = append(out, p)
		}
	}
	return out
}

func (e *Editor) activePlugin(name string) *Plugin {
	if e.isPluginSessionDisabled(name) || e.isPluginConflicted(name) {
		return nil
	}
	if !slices.Contains(e.projectPlugins(), name) {
		return nil
	}
	p := e.plugin(name)
	if p != nil && p.RequireConsent && !e.ScriptPluginConsented(p.Name, p.capabilityNames()) {
		return nil
	}
	return p
}

// SubscribePluginLifecycle registers fn to be called on the editor goroutine whenever a plugin
// turns on (enabled == true, after OnEnable succeeds) or turns off (enabled == false, before OnDisable).
// It returns a function that removes the subscription.
func (e *Editor) SubscribePluginLifecycle(fn func(name string, enabled bool)) func() {
	if e == nil || fn == nil {
		return func() {}
	}
	e.nextPluginListener++
	id := e.nextPluginListener
	if e.pluginListeners == nil {
		e.pluginListeners = make(map[uint64]func(string, bool))
	}
	e.pluginListeners[id] = fn
	return func() {
		delete(e.pluginListeners, id)
	}
}

func (e *Editor) notifyPluginLifecycle(name string, enabled bool) {
	if e == nil || len(e.pluginListeners) == 0 {
		return
	}
	prev := e.inPluginLifecycle
	e.inPluginLifecycle = true
	defer func() { e.inPluginLifecycle = prev }()
	for _, id := range slices.Sorted(maps.Keys(e.pluginListeners)) {
		if fn, ok := e.pluginListeners[id]; ok {
			fn(name, enabled)
		}
	}
}

// PluginAgentTools returns the MCP tools contributed by the active plugin named pluginName,
// with each tool's Name resolved to its full MCP name ("plugin.<plugin>.<name>"):
// the plugin's explicit AgentTools followed by one generated zero-argument tool for each
// PluginCommand that declares an Action. Returns nil when pluginName is not currently active.
func (e *Editor) PluginAgentTools(pluginName string) []AgentTool {
	if e == nil || pluginName == "" {
		return nil
	}
	p := e.activePlugin(pluginName)
	if p == nil {
		return nil
	}
	out := make([]AgentTool, 0, len(p.AgentTools)+len(p.Commands))
	for _, t := range p.AgentTools {
		out = append(out, AgentTool{
			Name:        pluginAgentToolName(p.Name, t.Name),
			Title:       t.Title,
			Description: t.Description,
			InputSchema: slices.Clone(t.InputSchema),
			Action:      t.Action,
			Run:         t.Run,
		})
	}
	for _, c := range p.Commands {
		if c.Action == "" {
			continue
		}
		cmd := c
		owner := p
		fullID := pluginCommandID(owner.Name, cmd.ID)
		title := e.translatePluginText(owner, cmd.LabelKey, cmd.Label)
		desc := e.translatePluginText(owner, cmd.DescriptionKey, cmd.Description)
		if desc == "" {
			desc = title
		}
		out = append(out, AgentTool{
			Name:        fullID,
			Title:       title,
			Description: desc,
			InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`),
			Action:      cmd.Action,
			Run: func(ed *Editor, args json.RawMessage) (AgentResult, error) {
				if err := validateEmptyAgentArgs(args); err != nil {
					return AgentResult{}, err
				}
				if ed == nil || !ed.PluginEnabled(owner.Name) {
					return AgentResult{}, fmt.Errorf("%w: %q", ErrCommandNotFound, fullID)
				}
				if cmd.Enabled != nil && !cmd.Enabled(ed) {
					return AgentResult{}, fmt.Errorf("%w: %q", ErrCommandDisabled, fullID)
				}
				if err := cmd.Run(ed); err != nil {
					return AgentResult{}, err
				}
				label := ed.translatePluginText(owner, cmd.LabelKey, cmd.Label)
				if label == "" {
					label = fullID
				}
				return AgentResult{
					Text:       fmt.Sprintf("Ran %s.", label),
					Structured: map[string]any{"command": fullID, "ok": true},
				}, nil
			},
		})
	}
	return out
}

// PluginContextActions returns the context-menu actions contributed by the active plugin named pluginName
// with Label and Group resolved in the editor's active language, or nil when pluginName is not currently active.
func (e *Editor) PluginContextActions(pluginName string) []ContextAction {
	if e == nil || pluginName == "" {
		return nil
	}
	p := e.activePlugin(pluginName)
	if p == nil || len(p.ContextActions) == 0 {
		return nil
	}
	out := make([]ContextAction, len(p.ContextActions))
	for i, a := range p.ContextActions {
		a.Label = e.translatePluginText(p, a.LabelKey, a.Label)
		a.Group = e.translatePluginText(p, a.GroupKey, a.Group)
		out[i] = a
	}
	return out
}

func (e *Editor) pluginContextMenuDigest(target ContextTarget, ref ContextRef) string {
	if e == nil {
		return ""
	}
	var b strings.Builder
	for _, p := range e.activePlugins() {
		var matched strings.Builder
		for _, a := range p.ContextActions {
			if a.Target != target {
				continue
			}
			if a.Applies != nil && !a.Applies(e, ref) {
				continue
			}
			matched.WriteByte('|')
			matched.WriteString(a.ID)
			matched.WriteByte(':')
			matched.WriteString(e.translatePluginText(p, a.GroupKey, a.Group))
			matched.WriteByte(':')
			matched.WriteString(e.translatePluginText(p, a.LabelKey, a.Label))
			if a.Danger {
				matched.WriteString(":danger")
			}
		}
		if matched.Len() > 0 {
			if b.Len() == 0 {
				b.WriteString(e.ResolvedLanguage())
			}
			b.WriteByte('\n')
			b.WriteString(p.Name)
			b.WriteString(matched.String())
		}
	}
	return b.String()
}

func (e *Editor) pluginContextMenuItems(
	_ *core.Scope,
	_ *core.Signal[uint64],
	target ContextTarget,
	ref ContextRef,
	testIDPrefix string,
	leadingSep bool,
	mutDisabled func() bool,
) []core.Node {
	if e == nil {
		return nil
	}
	type menuEntry struct {
		groupName string
		node      core.Node
		children  []core.Node
	}
	var out []core.Node
	backLabel := e.T("contextMenu.back")
	for _, p := range e.activePlugins() {
		var entries []menuEntry
		groupIdx := make(map[string]int)
		for _, a := range p.ContextActions {
			if a.Target != target {
				continue
			}
			if a.Applies != nil && !a.Applies(e, ref) {
				continue
			}
			act := a
			label := e.translatePluginText(p, act.LabelKey, act.Label)
			if label == "" {
				label = act.ID
			}
			var itemDisabled func() bool
			if act.Action != AgentRead {
				itemDisabled = mutDisabled
			}
			item := ui.MenuItem{
				TestID:   testIDPrefix + "-plugin-" + p.Name + "-" + act.ID,
				Text:     label,
				Disabled: itemDisabled,
				OnSelect: func() {
					e.report(act.Run(e, ref))
				},
			}
			if act.Danger {
				item.Variant = ui.MenuItemDanger
			}
			groupLabel := e.translatePluginText(p, act.GroupKey, act.Group)
			if groupLabel == "" {
				entries = append(entries, menuEntry{node: item})
				continue
			}
			if idx, ok := groupIdx[groupLabel]; ok {
				entries[idx].children = append(entries[idx].children, item)
			} else {
				groupIdx[groupLabel] = len(entries)
				entries = append(entries, menuEntry{groupName: groupLabel, children: []core.Node{item}})
			}
		}
		if len(entries) == 0 {
			continue
		}
		if len(out) > 0 || leadingSep {
			out = append(out, ui.MenuSeparator{})
		}
		usedSlugs := make(map[string]int)
		for _, ent := range entries {
			if ent.groupName == "" {
				out = append(out, ent.node)
				continue
			}
			slug := sanitizePluginMenuGroupSlug(ent.groupName)
			if count := usedSlugs[slug]; count > 0 {
				usedSlugs[slug] = count + 1
				slug = fmt.Sprintf("%s-%d", slug, count+1)
			} else {
				usedSlugs[slug] = 1
			}
			out = append(out, ui.Submenu{
				TestID:   testIDPrefix + "-plugin-" + p.Name + "-group-" + slug,
				Text:     ent.groupName,
				Back:     backLabel,
				Children: ent.children,
			})
		}
	}
	return out
}

func sanitizePluginMenuGroupSlug(group string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(group)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			prevDash = false
		case !prevDash && b.Len() > 0:
			b.WriteByte('-')
			prevDash = true
		}
	}
	slug := strings.TrimRight(b.String(), "-")
	if slug == "" {
		return "group"
	}
	return slug
}

type pluginContextMenuNodes struct {
	ed           *Editor
	rev          *core.Signal[uint64]
	target       ContextTarget
	ref          ContextRef
	testIDPrefix string
	leadingSep   bool
	disabled     func() bool
}

func (n pluginContextMenuNodes) Render(cx *core.Scope) core.Node {
	key := core.NewMemo(cx, func() string {
		_ = n.rev.Get()
		return n.ed.pluginContextMenuDigest(n.target, n.ref)
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		if key.Get() == "" {
			return core.Group{}
		}
		return core.Group(n.ed.pluginContextMenuItems(cx, n.rev, n.target, n.ref, n.testIDPrefix, n.leadingSep, n.disabled))
	})
}

func validateEmptyAgentArgs(args json.RawMessage) error {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var empty struct{}
	if err := dec.Decode(&empty); err != nil {
		return fmt.Errorf("arguments: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("arguments: more than one JSON value")
	}
	return nil
}

// syncPluginLifecycle reconciles enabled plugins with the open project's plugin list, calling OnDisable in reverse order for plugins turning off and OnEnable in project order for plugins turning on. Any OnEnable error disables that plugin for the current session without modifying game.yaml and returns a formatted message for each failure.
func (e *Editor) syncPluginLifecycle() []string {
	if e == nil || e.suppressPluginSync {
		return nil
	}
	listed := e.projectPlugins()
	listedSet := make(map[string]struct{}, len(listed))
	desiredReg := make(map[string]struct{}, len(listed))
	desiredOrder := make([]string, 0, len(listed))
	for _, name := range listed {
		if _, dup := listedSet[name]; dup {
			continue
		}
		listedSet[name] = struct{}{}
		if e.plugin(name) != nil {
			desiredReg[name] = struct{}{}
			desiredOrder = append(desiredOrder, name)
		}
	}
	// Clear session-disable and consent-decline state for any plugin removed from the project list so turning it back on later retries OnEnable and prompts again.
	for name := range e.sessionDisabledPlugins {
		if _, ok := listedSet[name]; !ok {
			delete(e.sessionDisabledPlugins, name)
		}
	}
	for name := range e.declinedConsentPlugins {
		if _, ok := listedSet[name]; !ok {
			delete(e.declinedConsentPlugins, name)
		}
	}
	e.pendingPluginConsent = slices.DeleteFunc(e.pendingPluginConsent, func(req PluginConsentRequest) bool {
		_, ok := listedSet[req.Plugin]
		return !ok
	})
	// Disable plugins leaving the on-set, in reverse order.
	var toDisable []string
	for i := len(e.enabledPlugins) - 1; i >= 0; i-- {
		name := e.enabledPlugins[i]
		if _, ok := desiredReg[name]; !ok {
			toDisable = append(toDisable, name)
			continue
		}
		if p := e.plugin(name); p != nil && p.RequireConsent && !e.ScriptPluginConsented(name, p.capabilityNames()) {
			toDisable = append(toDisable, name)
		}
	}
	if len(toDisable) > 0 {
		for _, name := range toDisable {
			delete(e.enabledPluginSet, name)
		}
		e.enabledPlugins = slices.DeleteFunc(e.enabledPlugins, func(name string) bool {
			_, ok := e.enabledPluginSet[name]
			return !ok
		})
		for _, name := range toDisable {
			e.notifyPluginLifecycle(name, false)
			if p := e.plugin(name); p != nil && p.OnDisable != nil {
				p.OnDisable(e)
			}
		}
	}
	// Recompute extension claims from plugins that remain enabled so conflicts clear cleanly if an earlier plugin turned off.
	e.pluginConflictProblems = nil
	claimedImporters := make(map[string]string)
	claimedPreviews := make(map[string]string)
	for _, name := range desiredOrder {
		if _, on := e.enabledPluginSet[name]; !on {
			continue
		}
		if p := e.plugin(name); p != nil {
			claimPluginExtensions(p, claimedImporters, claimedPreviews)
		}
	}
	// Enable plugins entering the on-set, in project order.
	var errs []string
	var newlyEnabled []string
	for _, name := range desiredOrder {
		if _, on := e.enabledPluginSet[name]; on {
			continue
		}
		if _, busy := e.enablingPlugins[name]; busy {
			continue
		}
		if e.isPluginSessionDisabled(name) {
			continue
		}
		p := e.plugin(name)
		if p == nil {
			continue
		}
		if err := e.PluginSettingsError(name); err != nil {
			if e.sessionDisabledPlugins == nil {
				e.sessionDisabledPlugins = make(map[string]error)
			}
			e.sessionDisabledPlugins[name] = err
			errs = append(errs, fmt.Sprintf("plugin %s: %v", name, err))
			continue
		}
		if prob, clash := firstPluginExtensionConflict(p, claimedImporters, claimedPreviews); clash {
			if e.pluginConflictProblems == nil {
				e.pluginConflictProblems = make(map[string]PluginProblem)
			}
			e.pluginConflictProblems[name] = prob
			errs = append(errs, prob.String())
			continue
		}
		if p.RequireConsent && !e.ScriptPluginConsented(name, p.capabilityNames()) {
			if !e.isPluginConsentDeclined(name) {
				e.enqueuePluginConsent(p)
			}
			continue
		}
		if p.OnEnable != nil {
			if e.enablingPlugins == nil {
				e.enablingPlugins = make(map[string]struct{})
			}
			e.enablingPlugins[name] = struct{}{}
			err := p.OnEnable(e)
			delete(e.enablingPlugins, name)
			if err != nil {
				if e.sessionDisabledPlugins == nil {
					e.sessionDisabledPlugins = make(map[string]error)
				}
				e.sessionDisabledPlugins[name] = err
				errs = append(errs, fmt.Sprintf("plugin %s: %v", name, err))
				continue
			}
		}
		if e.enabledPluginSet == nil {
			e.enabledPluginSet = make(map[string]struct{})
		}
		e.enabledPluginSet[name] = struct{}{}
		claimPluginExtensions(p, claimedImporters, claimedPreviews)
		newlyEnabled = append(newlyEnabled, name)
	}
	// Keep enabledPlugins ordered to match the project's current plugin order.
	nextOrder := make([]string, 0, len(e.enabledPluginSet))
	for _, name := range desiredOrder {
		if _, on := e.enabledPluginSet[name]; on {
			nextOrder = append(nextOrder, name)
		}
	}
	prevEnabled := slices.Clone(e.enabledPlugins)
	e.enabledPlugins = nextOrder
	if !slices.Equal(prevEnabled, nextOrder) {
		e.assetDrawer.drawerRev++
		e.importRev++
	}
	e.pruneResolvedDrawerProblems()
	for _, name := range newlyEnabled {
		e.notifyPluginLifecycle(name, true)
	}
	return errs
}

// disableAllPlugins disables every currently enabled plugin in reverse order and clears per-session disable errors.
func (e *Editor) disableAllPlugins() {
	if e == nil {
		return
	}
	toDisable := make([]string, 0, len(e.enabledPlugins))
	for i := len(e.enabledPlugins) - 1; i >= 0; i-- {
		toDisable = append(toDisable, e.enabledPlugins[i])
	}
	e.enabledPlugins = nil
	e.enabledPluginSet = nil
	e.sessionDisabledPlugins = nil
	e.pluginConflictProblems = nil
	e.pendingPluginConsent = nil
	e.declinedConsentPlugins = nil
	if len(toDisable) > 0 {
		e.assetDrawer.drawerRev++
		e.importRev++
	}
	for _, name := range toDisable {
		e.notifyPluginLifecycle(name, false)
		if p := e.plugin(name); p != nil && p.OnDisable != nil {
			p.OnDisable(e)
		}
	}
}

// emitPluginEvent delivers ev on the editor goroutine to every active plugin with a non-nil Events callback, in project order.
func (e *Editor) emitPluginEvent(ev Event) {
	if e == nil {
		return
	}
	active := e.activePlugins()
	for _, p := range active {
		if p.Events == nil {
			continue
		}
		if !e.PluginEnabled(p.Name) {
			continue
		}
		p.Events(e, ev)
	}
}

func (e *Editor) syncPluginSelectionSnapshot() {
	if e == nil {
		return
	}
	e.pluginSelPrimary = e.SelectedID
	e.pluginSelIDs = slices.Clone(e.SelectedIDs())
}

func (e *Editor) emitSelectionChangedIfNeeded() {
	if e == nil {
		return
	}
	curIDs := e.SelectedIDs()
	if e.SelectedID == e.pluginSelPrimary && slices.Equal(curIDs, e.pluginSelIDs) {
		return
	}
	e.syncPluginSelectionSnapshot()
	e.emitPluginEvent(Event{Kind: EventSelectionChanged})
}

// activePluginTool returns the active plugin tool, or nil when Tool is not ToolPlugin or its plugin is off.
func (e *Editor) activePluginTool() *PluginTool {
	if e.Tool != ToolPlugin {
		return nil
	}
	p := e.activePlugin(e.pluginTool.plugin)
	if p == nil {
		return nil
	}
	for i := range p.Tools {
		if p.Tools[i].ID == e.pluginTool.id {
			return &p.Tools[i]
		}
	}
	return nil
}

// dropStalePluginTool returns to ToolSelect when the active plugin tool's plugin is no longer on.
func (e *Editor) dropStalePluginTool() {
	if e.Tool == ToolPlugin && e.activePluginTool() == nil {
		e.CancelPluginDrag2D()
		e.ClearPluginHover2D()
		e.CancelPluginDrag3D()
		e.ClearPluginHover3D()
		e.Tool = ToolSelect
		e.pluginTool = pluginToolRef{}
	}
	if e.compGizmoDrag.active && e.componentGizmo3D(e.compGizmoDrag.component) != e.compGizmoDrag.gizmo {
		e.CancelComponentGizmoDrag3D()
	}
}

func (e *Editor) activePluginToolSupports3D() bool {
	t := e.activePluginTool()
	return t != nil && t.supports3D()
}

// ensureViewModeForPluginTool switches the viewport to 2D or 3D when the plugin tool supports only one mode,
// keeping the current mode when the tool supports both.
func (e *Editor) ensureViewModeForPluginTool(plugin, id string) {
	p := e.activePlugin(plugin)
	if p == nil {
		return
	}
	for i := range p.Tools {
		if p.Tools[i].ID == id {
			s2 := p.Tools[i].supports2D()
			s3 := p.Tools[i].supports3D()
			if s2 && !s3 {
				e.SetViewMode(ViewMode2D)
			} else if s3 && !s2 {
				e.SetViewMode(ViewMode3D)
			}
			return
		}
	}
}

// pluginComponentGizmo3D returns the ComponentGizmo3D of the first active plugin in game.yaml plugins: order that handles component.
func (e *Editor) pluginComponentGizmo3D(component string) *ComponentGizmo3D {
	for _, p := range e.activePlugins() {
		for i := range p.Gizmos3D {
			if p.Gizmos3D[i].Component == component {
				return &p.Gizmos3D[i]
			}
		}
	}
	return nil
}

// pluginInspector returns the inspector of the first plugin that is on, in the project's order, that draws component, and that plugin's name.
func (e *Editor) pluginInspector(component string) (*Inspector, string) {
	for _, p := range e.activePlugins() {
		for i := range p.Inspectors {
			if p.Inspectors[i].Component == component {
				return &p.Inspectors[i], p.Name
			}
		}
	}
	return nil, ""
}

// toolLabel names the active tool for the status bar.
func (e *Editor) toolLabel() string {
	if t := e.activePluginTool(); t != nil {
		return e.translatePluginText(e.activePlugin(e.pluginTool.plugin), t.LabelKey, t.Label)
	}
	return e.localizedToolName(e.Tool)
}

// dockedPanel is a plugin's panel with the plugin's name.
type dockedPanel struct {
	plugin string
	owner  *Plugin
	panel  *Panel
}

// pluginPanelView is one docked plugin panel: its title above its content, which scrolls.
func pluginPanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], dp dockedPanel) core.Node {
	colors := ui.ColorsOf(cx)
	ref := panelRef{dp.plugin, dp.panel.ID}
	return core.View{
		TestID: "plugin-panel-" + dp.plugin + "-" + dp.panel.ID,
		Style: core.Style{
			FlexGrow:   1,
			FlexShrink: core.Shrink(1),
			FlexBasis:  core.Pt(0),
			MinWidth:   core.Pt(0),
			MinHeight:  core.Pt(0),
			Background: colors.Inset(),
			Padding:    core.All(10),
			Gap:        8,
		},
		StyleFunc: func() core.Style {
			_ = rev.Get()
			if ed.focusedPluginPanel == ref {
				return core.Style{
					BorderWidth: 1,
					BorderColor: colors.Accent(),
				}
			}
			return core.Style{}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					_ = rev.Get()
					return ed.translatePluginText(dp.owner, dp.panel.TitleKey, dp.panel.Title)
				},
				Style: core.Style{
					FontSize:   13,
					FontWeight: 700,
					Color:      colors.Text(),
				},
			},
			ui.ScrollView{
				Style:        core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinHeight: core.Pt(0)},
				ContentStyle: core.Style{Gap: 6},
				Children:     []core.Node{dp.panel.View(cx, ed, rev)},
			},
		},
	}
}

// pluginToolsView is the tool bar group of the active plugins' tools that support mode (ViewMode2D or ViewMode3D), or nothing when they have none.
func pluginToolsView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], disabled func() bool, mode ViewMode) core.Node {
	matches := func(t PluginTool) bool {
		if mode == ViewMode3D {
			return t.supports3D()
		}
		return t.supports2D()
	}
	key := core.NewMemo(cx, func() string {
		_ = rev.Get()
		var b strings.Builder
		for _, p := range ed.activePlugins() {
			for _, t := range p.Tools {
				if !matches(t) {
					continue
				}
				// Names and IDs have no control characters, so the NUL separators keep two different sets of tools from giving the same key.
				b.WriteString(p.Name)
				b.WriteByte(0)
				b.WriteString(t.ID)
				b.WriteByte(0)
			}
		}
		return b.String()
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		if key.Get() == "" {
			return nil
		}
		var buttons []core.Node
		for _, p := range ed.activePlugins() {
			for _, t := range p.Tools {
				if !matches(t) {
					continue
				}
				ref := pluginToolRef{p.Name, t.ID}
				buttons = append(buttons, ui.ToggleButton{
					TestID:   "tool-" + ref.plugin + "-" + ref.id,
					Text:     ed.translatePluginText(p, t.LabelKey, t.Label),
					Disabled: disabled,
					On: func() bool {
						_ = rev.Get()
						return ed.Tool == ToolPlugin && ed.pluginTool == ref
					},
					OnChange: func(on bool) {
						if on {
							ed.report(ed.SetPluginTool(ref.plugin, ref.id))
						}
					},
				})
			}
		}
		return ui.ToolbarGroup{Label: ed.T("toolbar.group.pluginTools"), Children: buttons}
	})
}
