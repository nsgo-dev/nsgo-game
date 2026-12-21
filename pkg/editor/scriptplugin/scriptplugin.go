// Package scriptplugin is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// It runs editor plugins written as sandboxed TSX scripts. A script plugin is a mod whose mod.yaml (version 2) sets target: editor, in a directory of its own under the project's editor/plugins/; a Host loads each one on package modding's sandbox and registers it with the editor as an ordinary editor.Plugin named after its directory, so game.yaml's plugins: list turns it on and off, PluginProblems reports it and its lifecycle hooks run as a Go plugin's do.
//
// A script reaches the editor through the "editor" TSX module, whose functions each need a host capability the plugin requests in mod.yaml: CapPanel for registerPanel, CapCommand for registerCommand, CapContextAction for registerContextAction, CapSceneRead for selection, object and component, and CapSceneEdit for setComponentField, moveObject and deleteObject. Every edit goes through the Editor method of the same name, so it is one undoable History entry, and the edits one command or context action makes are grouped into one entry that a single Undo reverts. A script that throws an error it does not catch fails only its own plugin: its edits in that callback are undone, the editor turns the plugin off for the session (Editor.SuspendPlugin) and shows the error, and Reload tries it again.
//
// Inspectors, viewport tools, gizmos, importers and build hooks stay Go-only.
package scriptplugin

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload"
	"github.com/nsgo-dev/nsgo-tsx/pkg/tsx"
	"github.com/nsgo-dev/nsgo/core"
)

// Dir is where a project keeps its script plugins, one directory per plugin, relative to the project root.
const Dir = "editor/plugins"

// Options configures a Host.
type Options struct {
	// GameVersion, when non-empty, is checked against each plugin's gameVersion constraint, as modding.ManagerOptions.GameVersion is.
	GameVersion string
	// Limits overrides tsx.DefaultLimits for each plugin's sandbox.
	Limits *tsx.Limits
	// RequireConsent makes the host wait for the user to approve a script plugin's requested capabilities (recorded in the user's editor settings, not game.yaml) before executing its script.
	RequireConsent bool
}

// Host loads a project's script plugins into one editor. Its methods run on the editor goroutine, as the editor's do.
type Host struct {
	cx             *core.Scope
	ed             *editor.Editor
	mgr            *modding.Manager
	requireConsent bool
	fsys           fs.FS
	loaded         bool
	loading        bool
	closed         bool
	byName         map[string]*scriptPlugin
	byMod          map[string]*scriptPlugin
	order          []string
	watchers       []*hotreload.Watcher
}

// scriptPlugin is one script plugin: its editor name, its mod and what its script registered.
type scriptPlugin struct {
	name  string
	modID string
	// caps are the host capabilities requested by this plugin's mod.yaml, in prompt order.
	caps []editor.PluginCapability
	// awaitingConsent is set when RequireConsent deferred executing the script until the user approves caps.
	awaitingConsent bool
	// reg is what the running script registered; pending collects what a load in progress registers.
	reg     *registry
	pending *registry
	// version changes when the script reloads, so its panels mount the new views.
	version *core.Signal[uint64]
	err     error
	// undiscovered is set when the plugin's mod.yaml failed, so it has no mod to load or reload.
	undiscovered bool
}

// New returns a Host that loads script plugins into ed, running their sandboxes under cx; disposing cx unloads them.
func New(cx *core.Scope, ed *editor.Editor, opts Options) *Host {
	h := &Host{
		cx:             cx,
		ed:             ed,
		requireConsent: opts.RequireConsent,
		byName:         map[string]*scriptPlugin{},
		byMod:          map[string]*scriptPlugin{},
	}
	limits := opts.Limits
	if limits == nil {
		d := tsx.DefaultLimits
		limits = &d
	}
	h.mgr = modding.NewManager(cx, modding.ManagerOptions{
		Target:       modding.TargetEditor,
		GameVersion:  opts.GameVersion,
		Limits:       limits,
		Modules:      []modding.ModModule{module(h)},
		Capabilities: Capabilities(),
	})
	return h
}

// Manager returns the mod manager running the plugins' scripts, for their logs and state.
func (h *Host) Manager() *modding.Manager { return h.mgr }

// LoadProject loads the script plugins under projectDir's Dir, as Load does; a project without that directory has none and LoadProject returns nil.
func (h *Host) LoadProject(projectDir string) error {
	dir := filepath.Join(projectDir, filepath.FromSlash(Dir))
	if fi, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("scriptplugin: %w", err)
	} else if !fi.IsDir() {
		return fmt.Errorf("scriptplugin: %s is not a directory", dir)
	}
	return h.Load(os.DirFS(dir))
}

// Load discovers the script plugins in the directories directly under fsys, loads their scripts and registers each with the editor under its directory's name, which must be a valid plugin name (manifest.ValidateName). A plugin whose mod.yaml, script or registrations fail is still registered, without contributions and with an OnEnable that returns the failure, so the editor shows why it cannot turn on; Load returns the failures joined. A Host loads once; a second call returns an error.
func (h *Host) Load(fsys fs.FS) error {
	if h.loaded {
		return errors.New("scriptplugin: plugins already loaded")
	}
	h.loaded = true
	h.fsys = fsys
	_, discoverErr := h.mgr.DiscoverFS(fsys)
	var errs []error
	if discoverErr != nil {
		errs = append(errs, discoverErr)
	}
	infos := h.mgr.List()
	for _, info := range infos {
		if err := manifest.ValidateName(info.Dir); err != nil {
			errs = append(errs, fmt.Errorf("scriptplugin: %s: %w; rename the plugin's directory", info.Dir, err))
			continue
		}
		sp := &scriptPlugin{
			name:    info.Dir,
			modID:   info.Manifest.ID,
			caps:    requestedCapabilities(info.Manifest),
			version: core.NewSignal(h.cx, uint64(0)),
		}
		if _, dup := h.byName[sp.name]; dup {
			continue
		}
		h.byName[sp.name] = sp
		h.order = append(h.order, sp.name)
		if info.Error != nil {
			// DiscoverFS already returned this failure among discoverErr.
			sp.err = info.Error
			sp.undiscovered = true
			continue
		}
		h.byMod[sp.modID] = sp
	}
	if !h.requireConsent {
		h.loading = true
		_ = h.mgr.LoadAll()
		h.loading = false
	} else {
		for _, name := range h.order {
			sp := h.byName[name]
			if sp.err != nil || sp.undiscovered {
				continue
			}
			if h.ed.ScriptPluginConsented(sp.name, capabilityNames(sp.caps)) {
				h.loading = true
				_ = h.mgr.Load(sp.modID)
				h.loading = false
			} else {
				sp.awaitingConsent = true
			}
		}
	}
	for _, name := range h.order {
		sp := h.byName[name]
		if sp.err == nil && !sp.awaitingConsent {
			if info, ok := h.mgr.Info(sp.modID); ok && info.State != modding.StateLoaded {
				sp.err = info.Error
				if sp.err == nil {
					sp.err = fmt.Errorf("scriptplugin: %s did not load (%s)", name, info.State)
				}
			}
		}
		sp.reg = sp.pending
		sp.pending = nil
		if sp.reg == nil || sp.err != nil {
			sp.reg = newRegistry()
		}
		if sp.err != nil && !sp.undiscovered {
			errs = append(errs, fmt.Errorf("scriptplugin: %s: %w", name, sp.err))
		}
		if err := h.ed.RegisterPlugin(h.editorPlugin(sp)); err != nil {
			sp.err = err
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Reload reads plugin name's mod.yaml and script again and replaces its contributions in the editor (Editor.ReplacePlugin): its panels mount the new views, its commands and context actions are registered anew, and the undo history is kept. A mod.yaml that no longer validates is reported and the running version stays. A script that fails to load is reported, and the plugin stays registered without contributions and off for the session until a later Reload succeeds.
func (h *Host) Reload(name string) error {
	sp, ok := h.byName[name]
	if !ok {
		return fmt.Errorf("scriptplugin: no script plugin %q", name)
	}
	if sp.undiscovered || h.byMod[sp.modID] != sp {
		return fmt.Errorf("scriptplugin: %s: %w; correct its mod.yaml and reopen the project", name, sp.err)
	}
	if h.requireConsent && h.fsys != nil {
		if data, err := fs.ReadFile(h.fsys, path.Join(sp.name, modding.ManifestFile)); err == nil {
			if mm, err := modding.ParseManifest(data); err == nil && mm.ID == sp.modID && mm.Target.Effective() == modding.TargetEditor {
				newCaps := requestedCapabilities(mm)
				if !h.ed.ScriptPluginConsented(sp.name, capabilityNames(newCaps)) {
					_ = h.mgr.Unload(sp.modID)
					sp.awaitingConsent = true
					sp.caps = newCaps
					sp.err = nil
					sp.reg = newRegistry()
					sp.pending = nil
					h.bump(sp)
					return h.ed.ReplacePlugin(h.editorPlugin(sp))
				}
			}
		}
	}
	return h.reloadNow(sp)
}

func (h *Host) reloadNow(sp *scriptPlugin) error {
	sp.pending = nil
	h.loading = true
	err := h.mgr.Reload(sp.modID)
	h.loading = false
	if err != nil {
		sp.pending = nil
		if info, ok := h.mgr.Info(sp.modID); ok && info.State == modding.StateLoaded {
			// The manifest was refused before the running version unloaded.
			return err
		}
		sp.awaitingConsent = false
		sp.err = err
		sp.reg = newRegistry()
		h.bump(sp)
		if rerr := h.ed.ReplacePlugin(h.editorPlugin(sp)); rerr != nil {
			return errors.Join(err, rerr)
		}
		h.ed.SuspendPlugin(sp.name, err)
		return err
	}
	if info, ok := h.mgr.Info(sp.modID); ok {
		sp.caps = requestedCapabilities(info.Manifest)
	}
	sp.awaitingConsent = false
	sp.err = nil
	sp.reg = sp.pending
	sp.pending = nil
	if sp.reg == nil {
		sp.reg = newRegistry()
	}
	h.bump(sp)
	if err := h.ed.ReplacePlugin(h.editorPlugin(sp)); err != nil {
		sp.err = err
		h.ed.SuspendPlugin(sp.name, err)
		return err
	}
	return nil
}

func (h *Host) activateConsented(sp *scriptPlugin) error {
	if sp.undiscovered {
		return sp.err
	}
	if sp.awaitingConsent {
		return h.Reload(sp.name)
	}
	return h.ed.ReplacePlugin(h.editorPlugin(sp))
}

// Plugins returns the names of the script plugins Load found, in load order.
func (h *Host) Plugins() []string { return slices.Clone(h.order) }

// Err returns why plugin name cannot run: the failure of its mod.yaml, its script or a callback that faulted, or nil while it is healthy or unknown.
func (h *Host) Err(name string) error {
	if sp, ok := h.byName[name]; ok {
		return sp.err
	}
	return nil
}

// bump tells the plugin's mounted panels that its script changed.
func (h *Host) bump(sp *scriptPlugin) {
	sp.version.Update(func(v uint64) uint64 { return v + 1 })
}

// fault turns sp off for the session after its script failed with err.
func (h *Host) fault(sp *scriptPlugin, err error) {
	if err == nil {
		return
	}
	sp.err = err
	h.ed.SuspendPlugin(sp.name, err)
}

// editorPlugin builds the editor plugin of sp from what its script registered. Its callbacks look their registration up by ID when they run, so a reload that keeps an ID keeps working through a stale copy.
func (h *Host) editorPlugin(sp *scriptPlugin) editor.Plugin {
	p := editor.Plugin{
		Name:           sp.name,
		API:            gameplugin.APIVersion,
		Script:         true,
		RequireConsent: h.requireConsent && !sp.undiscovered,
		Capabilities:   slices.Clone(sp.caps),
		OnEnable: func(*editor.Editor) error {
			return sp.err
		},
	}
	if h.requireConsent && !sp.undiscovered {
		p.OnConsent = func(*editor.Editor) error {
			return h.activateConsented(sp)
		}
	}
	action := editor.AgentRead
	if h.holds(sp, CapSceneEdit) {
		action = editor.AgentEdit
	}
	for _, pn := range sp.reg.panels {
		id := pn.id
		p.Panels = append(p.Panels, editor.Panel{
			ID:    pn.id,
			Title: pn.title,
			Dock:  pn.dock,
			View: func(_ *core.Scope, _ *editor.Editor, rev *core.Signal[uint64]) core.Node {
				return h.panelView(sp, id, rev)
			},
		})
	}
	for _, c := range sp.reg.commands {
		id, label := c.id, c.label
		p.Commands = append(p.Commands, editor.PluginCommand{
			ID:     c.id,
			Label:  c.label,
			Action: action,
			Run: func(*editor.Editor) error {
				cmd, ok := sp.reg.command(id)
				if !ok {
					return fmt.Errorf("scriptplugin: %s: command %q is gone", sp.name, id)
				}
				return h.call(sp, label, cmd.run)
			},
		})
	}
	for _, a := range sp.reg.actions {
		id, label := a.id, a.label
		p.ContextActions = append(p.ContextActions, editor.ContextAction{
			ID:     a.id,
			Label:  a.label,
			Target: a.target,
			Action: action,
			Run: func(_ *editor.Editor, ref editor.ContextRef) error {
				act, ok := sp.reg.action(id)
				if !ok {
					return fmt.Errorf("scriptplugin: %s: context action %q is gone", sp.name, id)
				}
				arg := contextRefValue(ref)
				return h.call(sp, label, func() { act.run(arg) })
			},
		})
	}
	return p
}

// call runs fn, a callback of sp's script, as one undoable step labeled label: the edits it makes are grouped, and when the script throws, they are undone and sp turns off.
func (h *Host) call(sp *scriptPlugin, label string, fn func()) error {
	if sp.err != nil {
		return sp.err
	}
	var fault error
	err := h.ed.History.Group(label, func() error {
		if err := h.mgr.Run(sp.modID, fn); err != nil {
			fault = err
			return err
		}
		return nil
	})
	if fault != nil {
		if info, ok := h.mgr.Info(sp.modID); ok && info.State == modding.StateFailed {
			h.fault(sp, fault)
		}
	}
	return err
}

// panelView is the content of sp's panel id: the view the script registered, built again when the editor's state or the script changes, inside a boundary that turns the plugin off when the view throws.
func (h *Host) panelView(sp *scriptPlugin, id string, rev *core.Signal[uint64]) core.Node {
	return core.Dynamic(func(*core.Scope) core.Node {
		rev.Get()
		sp.version.Get()
		return core.Catch{
			Try: func(cx *core.Scope) core.Node {
				pn, ok := sp.reg.panel(id)
				if !ok || sp.err != nil {
					return core.View{}
				}
				// The script's view runs as its node renders, after Run returns, so what it calls there sees the plugin as its caller through cx (https://github.com/nsgo-dev/nsgo/issues/3203).
				if err := h.mgr.ProvideMod(cx, sp.modID); err != nil {
					h.cx.Post(func() { h.fault(sp, err) })
					return core.View{}
				}
				var node core.Node
				if err := h.mgr.Run(sp.modID, func() { node = pn.view() }); err != nil {
					h.cx.Post(func() { h.fault(sp, err) })
					return core.View{}
				}
				if node == nil {
					return core.View{}
				}
				return node
			},
			Fallback: func(_ *core.Scope, err error, _ func()) core.Node {
				h.cx.Post(func() { h.fault(sp, err) })
				return core.View{}
			},
		}
	})
}

// contextRefValue is the target a context action's script receives: an object with the fields of ref its target sets.
func contextRefValue(ref editor.ContextRef) map[string]any {
	out := map[string]any{}
	if ref.ObjectID != "" {
		out["objectId"] = ref.ObjectID
	}
	if ref.Layer != "" {
		out["layer"] = ref.Layer
	}
	if ref.Component != "" {
		out["component"] = ref.Component
	}
	if ref.File != "" {
		out["file"] = ref.File
	}
	return out
}

// WriteDTS writes the TypeScript declarations script plugins compile against into dir: game.d.ts for the game module and editor.d.ts for Module.
func WriteDTS(dir string) error {
	return modding.WriteModAPIDTS(dir, modding.ManagerOptions{
		Modules:      []modding.ModModule{module(nil)},
		Capabilities: Capabilities(),
	})
}

// requestedCapabilities maps mod.yaml's requested capabilities (host and built-in) to their prompt metadata, ordered by Capabilities() first and sorted alphabetically for any remaining capabilities.
func requestedCapabilities(mm modding.ModManifest) []editor.PluginCapability {
	names := make([]string, 0, len(mm.HostCapabilities)+4)
	names = append(names, mm.HostCapabilities...)
	names = append(names, mm.Capabilities.Names()...)
	if len(names) == 0 {
		return nil
	}
	docs := make(map[string]string, len(Capabilities()))
	order := make([]string, 0, len(Capabilities()))
	for _, c := range Capabilities() {
		docs[c.Name] = c.Doc
		order = append(order, c.Name)
	}
	present := make(map[string]struct{}, len(names))
	for _, n := range names {
		present[n] = struct{}{}
	}
	var out []editor.PluginCapability
	for _, n := range order {
		if _, ok := present[n]; ok {
			out = append(out, editor.PluginCapability{Name: n, Doc: docs[n]})
			delete(present, n)
		}
	}
	if len(present) > 0 {
		extras := make([]string, 0, len(present))
		for n := range present {
			extras = append(extras, n)
		}
		slices.Sort(extras)
		for _, n := range extras {
			out = append(out, editor.PluginCapability{Name: n})
		}
	}
	return out
}

func capabilityNames(caps []editor.PluginCapability) []string {
	if len(caps) == 0 {
		return nil
	}
	out := make([]string, len(caps))
	for i, c := range caps {
		out[i] = c.Name
	}
	return out
}
