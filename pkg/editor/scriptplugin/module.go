package scriptplugin

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo/core"
)

// Module is the TSX import specifier of the editor API script plugins import, as in import { registerCommand } from "editor".
const Module = "editor"

// The host capabilities a script plugin requests in mod.yaml's capabilities list to call the editor module's functions.
const (
	// CapPanel allows registerPanel.
	CapPanel = "editor.panel"
	// CapCommand allows registerCommand.
	CapCommand = "editor.command"
	// CapContextAction allows registerContextAction.
	CapContextAction = "editor.contextAction"
	// CapSceneRead allows selection, object and component.
	CapSceneRead = "scene.read"
	// CapSceneEdit allows setComponentField, moveObject and deleteObject.
	CapSceneEdit = "scene.edit"
)

// Capabilities returns the host capabilities the editor module declares, with what each allows, in the order a consent prompt lists them.
func Capabilities() []modding.HostCapability {
	return []modding.HostCapability{
		{Name: CapPanel, Doc: "Dock panels in the editor window."},
		{Name: CapCommand, Doc: "Add commands to the command palette, the menu bar and the agent's tools."},
		{Name: CapContextAction, Doc: "Add actions to the context menus of objects, components, files and layers."},
		{Name: CapSceneRead, Doc: "Read the selection and the open scene's objects and components."},
		{Name: CapSceneEdit, Doc: "Change component fields, move objects and delete objects, as undoable edits."},
	}
}

func init() {
	// Register the module's signatures before any TSX runtime starts; each Host binds its own functions.
	modding.RegisterModule(module(nil))
}

// module is the editor module bound to h; with h nil it only declares the functions' signatures.
func module(h *Host) modding.ModModule {
	caps := Capabilities()
	names := make([]string, len(caps))
	for i, c := range caps {
		names[i] = c.Name
	}
	return modding.ModModule{
		Name:         Module,
		Capabilities: names,
		Doc:          "The editor API of script plugins (mod.yaml target: editor). Each function needs the capability its comment names.",
		Funcs: map[string]any{
			"registerPanel": func(cx *core.Scope, id, title, dock string, view func() core.Node) error {
				return h.registerPanel(cx, id, title, dock, view)
			},
			"registerCommand": func(cx *core.Scope, id, label string, run func()) error {
				return h.registerCommand(cx, id, label, run)
			},
			"registerContextAction": func(cx *core.Scope, target, id, label string, run func(ref map[string]any)) error {
				return h.registerContextAction(cx, target, id, label, run)
			},
			"selection": func(cx *core.Scope) ([]string, error) {
				return h.selection(cx)
			},
			"object": func(cx *core.Scope, id string) (map[string]any, error) {
				return h.object(cx, id)
			},
			"component": func(cx *core.Scope, id, name string) (map[string]any, error) {
				return h.component(cx, id, name)
			},
			"setComponentField": func(cx *core.Scope, id, component, field string, value any) error {
				return h.setComponentField(cx, id, component, field, value)
			},
			"moveObject": func(cx *core.Scope, id string, x, y float64) error {
				return h.moveObject(cx, id, x, y)
			},
			"deleteObject": func(cx *core.Scope, id string) error {
				return h.deleteObject(cx, id)
			},
		},
	}
}

// registry is what a script registered while it loaded.
type registry struct {
	panels   []panelReg
	commands []commandReg
	actions  []actionReg
}

type panelReg struct {
	id, title string
	dock      editor.Dock
	view      func() core.Node
}

type commandReg struct {
	id, label string
	run       func()
}

type actionReg struct {
	id, label string
	target    editor.ContextTarget
	run       func(map[string]any)
}

func newRegistry() *registry { return &registry{} }

func (r *registry) panel(id string) (panelReg, bool) {
	i := slices.IndexFunc(r.panels, func(p panelReg) bool { return p.id == id })
	if i < 0 {
		return panelReg{}, false
	}
	return r.panels[i], true
}

func (r *registry) command(id string) (commandReg, bool) {
	i := slices.IndexFunc(r.commands, func(c commandReg) bool { return c.id == id })
	if i < 0 {
		return commandReg{}, false
	}
	return r.commands[i], true
}

func (r *registry) action(id string) (actionReg, bool) {
	i := slices.IndexFunc(r.actions, func(a actionReg) bool { return a.id == id })
	if i < 0 {
		return actionReg{}, false
	}
	return r.actions[i], true
}

// usesID reports whether a command or context action already has id; they share the plugin's MCP tool names.
func (r *registry) usesID(id string) bool {
	_, cmd := r.command(id)
	_, act := r.action(id)
	return cmd || act
}

// caller returns the plugin whose script runs in cx after checking it holds capability for the module function fn.
func (h *Host) caller(cx *core.Scope, capability, fn string) (*scriptPlugin, error) {
	if h == nil {
		return nil, errors.New("scriptplugin: the editor module is not bound to a host")
	}
	api, err := modding.Caller(cx)
	if err != nil {
		return nil, err
	}
	if err := api.RequireHost(capability, Module+"."+fn); err != nil {
		return nil, err
	}
	sp, ok := h.byMod[api.Manifest().ID]
	if !ok {
		return nil, fmt.Errorf("scriptplugin: mod %q is not a script plugin of this editor", api.Manifest().ID)
	}
	return sp, nil
}

// registering returns the registry a loading script adds to, refusing registrations once the script has loaded, since the editor takes a plugin's contributions when it registers it.
func (h *Host) registering(sp *scriptPlugin, fn string) (*registry, error) {
	if !h.loading {
		return nil, fmt.Errorf("scriptplugin: %s: call %s while the script loads, at its top level", sp.name, fn)
	}
	if sp.pending == nil {
		sp.pending = newRegistry()
	}
	return sp.pending, nil
}

// checkID refuses an ID that is not 1 to 64 lower-case letters, digits and '-', the form of plugin names, which keeps test IDs and MCP tool names ("plugin.<plugin>.<id>") valid.
func checkID(kind, id string) error {
	if err := manifest.ValidateName(id); err != nil {
		return fmt.Errorf("scriptplugin: %s ID %q must be 1 to 64 lower-case letters, digits and '-', starting with a letter or digit", kind, id)
	}
	return nil
}

func checkLabel(kind, id, label string) error {
	if strings.TrimSpace(label) == "" {
		return fmt.Errorf("scriptplugin: %s %q needs a non-empty title", kind, id)
	}
	return nil
}

func (h *Host) registerPanel(cx *core.Scope, id, title, dock string, view func() core.Node) error {
	sp, err := h.caller(cx, CapPanel, "registerPanel")
	if err != nil {
		return err
	}
	reg, err := h.registering(sp, "registerPanel")
	if err != nil {
		return err
	}
	if err := checkID("panel", id); err != nil {
		return err
	}
	if err := checkLabel("panel", id, title); err != nil {
		return err
	}
	var d editor.Dock
	switch dock {
	case "left":
		d = editor.DockLeft
	case "right":
		d = editor.DockRight
	case "bottom":
		d = editor.DockBottom
	default:
		return fmt.Errorf("scriptplugin: panel %q dock %q must be left, right or bottom", id, dock)
	}
	if view == nil {
		return fmt.Errorf("scriptplugin: panel %q needs a view function", id)
	}
	if _, dup := reg.panel(id); dup {
		return fmt.Errorf("scriptplugin: panel %q is registered twice", id)
	}
	reg.panels = append(reg.panels, panelReg{id: id, title: title, dock: d, view: view})
	return nil
}

func (h *Host) registerCommand(cx *core.Scope, id, label string, run func()) error {
	sp, err := h.caller(cx, CapCommand, "registerCommand")
	if err != nil {
		return err
	}
	reg, err := h.registering(sp, "registerCommand")
	if err != nil {
		return err
	}
	if err := checkID("command", id); err != nil {
		return err
	}
	if err := checkLabel("command", id, label); err != nil {
		return err
	}
	if run == nil {
		return fmt.Errorf("scriptplugin: command %q needs a run function", id)
	}
	if reg.usesID(id) {
		return fmt.Errorf("scriptplugin: command %q: a command or context action already has this ID", id)
	}
	reg.commands = append(reg.commands, commandReg{id: id, label: label, run: run})
	return nil
}

func (h *Host) registerContextAction(cx *core.Scope, target, id, label string, run func(map[string]any)) error {
	sp, err := h.caller(cx, CapContextAction, "registerContextAction")
	if err != nil {
		return err
	}
	reg, err := h.registering(sp, "registerContextAction")
	if err != nil {
		return err
	}
	var t editor.ContextTarget
	switch target {
	case "object":
		t = editor.TargetObject
	case "component":
		t = editor.TargetComponent
	case "file":
		t = editor.TargetFile
	case "layer":
		t = editor.TargetLayer
	default:
		return fmt.Errorf("scriptplugin: context action %q target %q must be object, component, file or layer", id, target)
	}
	if err := checkID("context action", id); err != nil {
		return err
	}
	if err := checkLabel("context action", id, label); err != nil {
		return err
	}
	if run == nil {
		return fmt.Errorf("scriptplugin: context action %q needs a run function", id)
	}
	if reg.usesID(id) {
		return fmt.Errorf("scriptplugin: context action %q: a command or context action already has this ID", id)
	}
	reg.actions = append(reg.actions, actionReg{id: id, label: label, target: t, run: run})
	return nil
}

func (h *Host) selection(cx *core.Scope) ([]string, error) {
	if _, err := h.caller(cx, CapSceneRead, "selection"); err != nil {
		return nil, err
	}
	ids := h.ed.SelectedIDs()
	if ids == nil {
		ids = []string{}
	}
	return ids, nil
}

// object returns object id of the open scene as the script sees it: its id, name, prefab, layer, position and the sorted names of its components, or nil when the scene has no such object.
func (h *Host) object(cx *core.Scope, id string) (map[string]any, error) {
	if _, err := h.caller(cx, CapSceneRead, "object"); err != nil {
		return nil, err
	}
	obj, layer := h.ed.FindResolvedObject(id)
	if obj == nil {
		return nil, nil
	}
	comps := make([]string, 0, len(obj.Components))
	for name := range obj.Components {
		comps = append(comps, name)
	}
	slices.Sort(comps)
	return map[string]any{
		"id":         obj.ID,
		"name":       obj.Name,
		"prefab":     obj.Prefab,
		"layer":      layer,
		"x":          float64(obj.X),
		"y":          float64(obj.Y),
		"components": comps,
	}, nil
}

// component returns the fields the open scene sets on object id's component name, or nil when the object or component is missing.
func (h *Host) component(cx *core.Scope, id, name string) (map[string]any, error) {
	if _, err := h.caller(cx, CapSceneRead, "component"); err != nil {
		return nil, err
	}
	obj, _ := h.ed.FindResolvedObject(id)
	if obj == nil {
		return nil, nil
	}
	c, ok := obj.Components[name]
	if !ok {
		return nil, nil
	}
	fields, _ := c.(map[string]any)
	if fields == nil {
		return map[string]any{}, nil
	}
	// The script gets a deep copy: the bridge wraps a Go map as a live, writable object, so handing over the scene's own map would let a scene.read plugin change the scene without scene.edit, undo or dirty tracking.
	return cloneFields(fields), nil
}

// cloneFields deep-copies a component's field map, including nested maps and slices.
func cloneFields(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneFields(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = cloneValue(e)
		}
		return out
	case []string:
		return slices.Clone(x)
	case []float64:
		return slices.Clone(x)
	case []int:
		return slices.Clone(x)
	default:
		return v
	}
}

// editing checks that the calling plugin may edit the scene now: it holds CapSceneEdit and its script has finished loading, since a script's top level runs again on every reload.
func (h *Host) editing(cx *core.Scope, fn string) error {
	sp, err := h.caller(cx, CapSceneEdit, fn)
	if err != nil {
		return err
	}
	if h.loading {
		return fmt.Errorf("scriptplugin: %s: %s cannot run while the script loads; call it from a command, a context action or a panel", sp.name, fn)
	}
	return nil
}

func (h *Host) setComponentField(cx *core.Scope, id, component, field string, value any) error {
	if err := h.editing(cx, "setComponentField"); err != nil {
		return err
	}
	return h.ed.SetComponentField(id, component, field, value)
}

func (h *Host) moveObject(cx *core.Scope, id string, x, y float64) error {
	if err := h.editing(cx, "moveObject"); err != nil {
		return err
	}
	return h.ed.MoveObject(id, float32(x), float32(y))
}

func (h *Host) deleteObject(cx *core.Scope, id string) error {
	if err := h.editing(cx, "deleteObject"); err != nil {
		return err
	}
	return h.ed.DeleteObject(id)
}

// holds reports whether sp's script holds the host capability name.
func (h *Host) holds(sp *scriptPlugin, name string) bool {
	if sp.err != nil {
		return false
	}
	info, ok := h.mgr.Info(sp.modID)
	return ok && slices.Contains(info.HostCapabilities, name)
}
