package editor

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// PluginConsentRequest describes a script plugin waiting for the user to approve its requested capabilities before it runs.
type PluginConsentRequest struct {
	// Plugin is the script plugin's name (its directory name under editor/plugins/).
	Plugin string
	// Capabilities lists the host capabilities requested in the plugin's mod.yaml, in display order.
	Capabilities []PluginCapability
}

// scriptPluginConsentProjectKey returns the canonical per-computer project key used to store script plugin capability consent in EditorSettings.
func (e *Editor) scriptPluginConsentProjectKey() string {
	if e == nil {
		return ""
	}
	if e.ProjectPath != "" {
		dir := filepath.Dir(e.ProjectPath)
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		return filepath.ToSlash(filepath.Clean(dir))
	}
	if e.Project != nil && e.Project.ID != "" {
		return e.Project.ID
	}
	return ""
}

// ScriptPluginConsented reports whether the user's per-computer editor settings already record consent for script plugin name in the open project covering every capability in caps.
func (e *Editor) ScriptPluginConsented(name string, caps []string) bool {
	if e == nil || name == "" {
		return false
	}
	projKey := e.scriptPluginConsentProjectKey()
	if projKey == "" {
		return false
	}
	settings := e.Settings()
	for _, entry := range settings.ScriptPluginConsent {
		if entry.Project != projKey || entry.Plugin != name {
			continue
		}
		for _, want := range caps {
			if !slices.Contains(entry.Capabilities, want) {
				return false
			}
		}
		return true
	}
	return false
}

// GrantScriptPluginConsent records user consent for script plugin name's requested capabilities in the editor's per-user settings (never in game.yaml), persists settings when SettingsPath is set, and drops any pending consent prompt for name.
func (e *Editor) GrantScriptPluginConsent(name string, caps []string) error {
	if e == nil {
		return nil
	}
	projKey := e.scriptPluginConsentProjectKey()
	if projKey == "" {
		return ErrNoProject
	}
	dedup := make([]string, 0, len(caps))
	for _, c := range caps {
		if c == "" || slices.Contains(dedup, c) {
			continue
		}
		dedup = append(dedup, c)
	}
	slices.Sort(dedup)

	e.settingsMu.Lock()
	e.normalizeSettingsLocked()
	entries := cloneScriptPluginConsent(e.settings.ScriptPluginConsent)
	updated := false
	for i := range entries {
		if entries[i].Project == projKey && entries[i].Plugin == name {
			merged := slices.Clone(entries[i].Capabilities)
			for _, c := range dedup {
				if !slices.Contains(merged, c) {
					merged = append(merged, c)
				}
			}
			slices.Sort(merged)
			entries[i].Capabilities = merged
			updated = true
			break
		}
	}
	if !updated {
		entries = append(entries, ScriptPluginConsent{
			Project:      projKey,
			Plugin:       name,
			Capabilities: dedup,
		})
	}
	next := cloneScriptPluginConsent(entries)
	if err := validateScriptPluginConsent(next); err != nil {
		e.settingsMu.Unlock()
		return err
	}
	e.settings.ScriptPluginConsent = next
	e.settingsMu.Unlock()

	delete(e.declinedConsentPlugins, name)
	e.dropPendingPluginConsent(name)
	if err := e.persistEditorSettings(); err != nil {
		e.notify()
		return err
	}
	e.notify()
	return nil
}

// RevokeScriptPluginConsent removes the recorded capability consent for script plugin name in the open project from the editor's per-user settings and persists settings when SettingsPath is set.
func (e *Editor) RevokeScriptPluginConsent(name string) error {
	if e == nil {
		return nil
	}
	projKey := e.scriptPluginConsentProjectKey()
	if projKey == "" {
		return ErrNoProject
	}
	e.settingsMu.Lock()
	e.normalizeSettingsLocked()
	entries := slices.DeleteFunc(cloneScriptPluginConsent(e.settings.ScriptPluginConsent), func(c ScriptPluginConsent) bool {
		return c.Project == projKey && c.Plugin == name
	})
	if len(entries) == 0 {
		entries = nil
	}
	e.settings.ScriptPluginConsent = entries
	e.settingsMu.Unlock()
	if p := e.plugin(name); p != nil && p.RequireConsent {
		e.turnPluginOff(p)
		e.dropStalePluginTool()
		e.dropStaleFocusedPluginPanel()
		e.resyncPluginDocks()
	}
	if err := e.persistEditorSettings(); err != nil {
		e.notify()
		return err
	}
	e.notify()
	return nil
}

// PendingPluginConsent returns a copy of the first script plugin capability consent request waiting for the user's answer, or nil when none is pending.
func (e *Editor) PendingPluginConsent() *PluginConsentRequest {
	if e == nil || len(e.pendingPluginConsent) == 0 {
		return nil
	}
	req := e.pendingPluginConsent[0]
	req.Capabilities = slices.Clone(req.Capabilities)
	return &req
}

// PluginConsentOpen reports whether a script plugin capability consent dialog is currently waiting for the user's decision.
func (e *Editor) PluginConsentOpen() bool {
	return e != nil && len(e.pendingPluginConsent) > 0
}

// ApprovePluginConsent grants the currently pending script plugin's requested capabilities in the user's editor settings, activates the plugin (running its OnConsent hook if set), and advances to the next pending request, if any.
func (e *Editor) ApprovePluginConsent() error {
	if e == nil || len(e.pendingPluginConsent) == 0 {
		return nil
	}
	req := e.pendingPluginConsent[0]
	capNames := make([]string, len(req.Capabilities))
	for i, c := range req.Capabilities {
		capNames[i] = c.Name
	}
	if err := e.GrantScriptPluginConsent(req.Plugin, capNames); err != nil {
		return err
	}
	p := e.plugin(req.Plugin)
	if p != nil && p.OnConsent != nil {
		if err := p.OnConsent(e); err != nil {
			e.Status = fmt.Sprintf("plugin %s: %v", req.Plugin, err)
			e.notify()
			return err
		}
		return nil
	}
	enableErrs := e.syncPluginLifecycle()
	e.resyncPluginDocks()
	if len(enableErrs) > 0 {
		e.Status = strings.Join(enableErrs, "; ")
	} else if e.PluginEnabled(req.Plugin) {
		e.Status = "Plugin " + req.Plugin + " is on"
	}
	e.notify()
	return nil
}

// DeclinePluginConsent declines the currently pending script plugin's capability request for this session without running the script or modifying game.yaml or editor settings.
func (e *Editor) DeclinePluginConsent() {
	if e == nil || len(e.pendingPluginConsent) == 0 {
		return
	}
	req := e.pendingPluginConsent[0]
	e.pendingPluginConsent = slices.Delete(e.pendingPluginConsent, 0, 1)
	if e.declinedConsentPlugins == nil {
		e.declinedConsentPlugins = make(map[string]struct{})
	}
	e.declinedConsentPlugins[req.Plugin] = struct{}{}
	e.Status = fmt.Sprintf("Plugin %s was not allowed to run", req.Plugin)
	e.notify()
}

func (e *Editor) isPluginConsentDeclined(name string) bool {
	if e == nil || e.declinedConsentPlugins == nil {
		return false
	}
	_, declined := e.declinedConsentPlugins[name]
	return declined
}

func (e *Editor) enqueuePluginConsent(p *Plugin) {
	if e == nil || p == nil {
		return
	}
	req := PluginConsentRequest{
		Plugin:       p.Name,
		Capabilities: slices.Clone(p.Capabilities),
	}
	for i := range e.pendingPluginConsent {
		if e.pendingPluginConsent[i].Plugin == p.Name {
			e.pendingPluginConsent[i] = req
			return
		}
	}
	e.pendingPluginConsent = append(e.pendingPluginConsent, req)
}

func (e *Editor) dropPendingPluginConsent(name string) {
	if e == nil || len(e.pendingPluginConsent) == 0 {
		return
	}
	e.pendingPluginConsent = slices.DeleteFunc(e.pendingPluginConsent, func(req PluginConsentRequest) bool {
		return req.Plugin == name
	})
}
