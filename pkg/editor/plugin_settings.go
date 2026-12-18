package editor

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"go.yaml.in/yaml/v3"
)

// PluginSettings declares a plugin's per-project settings: typed fields whose values game.yaml keeps on the plugin's plugins: entry (project.Plugin.Settings) and Project Settings edits on a page of the plugin's own.
//
// The editor checks the stored values against Fields while the plugin is built in: an unknown key, a value of the wrong kind or one outside its range keeps the plugin off for the session and names the line and column in game.yaml. Defaults stay in Fields and are filled in only in memory (Editor.PluginSetting), so game.yaml holds only the keys someone set. A game reads the same values without the editor through project.File.PluginSettings.
type PluginSettings struct {
	// Fields are the settings in the order the page lists them, each a typed, range-checked sceneformat.Field with its default. Their kinds are limited to sceneformat.FieldBool, FieldInt, FieldFloat, FieldString, FieldStringList and FieldColor, which YAML holds as plain values. RegisterPlugin refuses an empty list and the fields sceneformat.ComponentRegistry.Register refuses.
	Fields []sceneformat.Field
	// Title is the page's tab label; empty uses the plugin's name.
	Title string
	// TitleKey is an optional localization key in the plugin's catalog used in place of Title when present.
	TitleKey string
	// View, when set, builds the page in place of the one generated from Fields. It reads rev inside reactive functions to follow the editor's state and changes values through Editor.SetPluginSetting and Editor.ResetPluginSetting, so every change is checked against Fields and can be undone.
	View func(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node
	// Keywords are extra words the Settings search finds the page by, besides its title and its fields' names and docs.
	Keywords []string
}

// pluginSettingKinds are the field kinds a plugin setting may have: those whose values YAML holds as plain scalars or lists, which project.Validate accepts.
var pluginSettingKinds = []sceneformat.FieldKind{
	sceneformat.FieldBool,
	sceneformat.FieldInt,
	sceneformat.FieldFloat,
	sceneformat.FieldString,
	sceneformat.FieldStringList,
	sceneformat.FieldColor,
}

// validatePluginSettings checks p.Settings and replaces it with a copy, keeping the checked fields in p.settingsTypes for later lookups.
func validatePluginSettings(p *Plugin, where string) error {
	if p.Settings == nil {
		return nil
	}
	s := *p.Settings
	if len(s.Fields) == 0 {
		return fmt.Errorf("%s: settings declare no fields", where)
	}
	for _, f := range s.Fields {
		if !slices.Contains(pluginSettingKinds, f.Kind) {
			return fmt.Errorf("%s: setting %q has kind %v; settings may be bool, int, float, string, []string or color", where, f.Name, f.Kind)
		}
	}
	for _, k := range s.Keywords {
		if strings.TrimSpace(k) == "" || hasControl(k) {
			return fmt.Errorf("%s: settings keyword %q is empty or has control characters", where, k)
		}
	}
	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{Name: p.Name, Fields: s.Fields}); err != nil {
		return fmt.Errorf("%s: settings: %w", where, err)
	}
	s.Fields = slices.Clone(s.Fields)
	s.Keywords = slices.Clone(s.Keywords)
	p.Settings = &s
	p.settingsTypes = reg
	return nil
}

// pluginSettingField returns the registered plugin name, which declares settings, and its normalized setting field key.
func (e *Editor) pluginSettingField(name, key string) (*Plugin, sceneformat.Field, error) {
	p := e.plugin(name)
	if p == nil {
		return nil, sceneformat.Field{}, fmt.Errorf("editor: plugin %q is not registered", name)
	}
	if p.Settings == nil {
		return nil, sceneformat.Field{}, fmt.Errorf("editor: plugin %q declares no settings", name)
	}
	t, _ := p.settingsTypes.Lookup(name)
	f, ok := t.Field(key)
	if !ok {
		return nil, sceneformat.Field{}, fmt.Errorf("editor: plugin %q has no setting %q (declared: %s)", name, key, strings.Join(t.FieldNames(), ", "))
	}
	return p, f, nil
}

// PluginSettingFields returns the setting fields the registered plugin name declares, with their defaults normalized, in the order its page lists them; nil when it is not registered or declares none.
func (e *Editor) PluginSettingFields(name string) []sceneformat.Field {
	p := e.plugin(name)
	if p == nil || p.Settings == nil {
		return nil
	}
	t, _ := p.settingsTypes.Lookup(name)
	return t.Fields
}

// PluginSetting returns the value of the setting key of the registered plugin name: the value game.yaml sets on the plugin's plugins: entry, normalized to the field's Go type, or the field's default when it sets none or sets a value the field refuses. It reports false when the plugin is not registered or declares no such setting.
func (e *Editor) PluginSetting(name, key string) (any, bool) {
	p, f, err := e.pluginSettingField(name, key)
	if err != nil {
		return nil, false
	}
	if e.Project != nil {
		if entry := e.Project.FindPlugin(name); entry != nil {
			if v, set := entry.Settings[key]; set {
				if norm, err := p.settingsTypes.CheckField(name, key, v); err == nil {
					return norm, true
				}
			}
		}
	}
	norm, _ := p.settingsTypes.CheckField(name, key, f.Default)
	return norm, true
}

// PluginSettingSet reports whether game.yaml sets the setting key on the plugins: entry of the plugin name, so that it does not take its default.
func (e *Editor) PluginSettingSet(name, key string) bool {
	if e.Project == nil {
		return false
	}
	entry := e.Project.FindPlugin(name)
	if entry == nil {
		return false
	}
	_, set := entry.Settings[key]
	return set
}

// SetPluginSetting sets the setting key of the plugin name to value on its plugins: entry in game.yaml, as one undoable step that SaveProject writes. The plugin must be registered, declare the setting and be listed by the open project; value must be of the field's kind and within its range, and is stored normalized (an int for a FieldInt, a float64 for a FieldFloat). Setting the value game.yaml already sets changes nothing. It returns ErrNoProject without a project and ErrPlaying while playing.
func (e *Editor) SetPluginSetting(name, key string, value any) error {
	if e.playing {
		return ErrPlaying
	}
	if e.Project == nil {
		return ErrNoProject
	}
	p, _, err := e.pluginSettingField(name, key)
	if err != nil {
		return err
	}
	entry := e.Project.FindPlugin(name)
	if entry == nil {
		return fmt.Errorf("editor: plugin %q is off; turn it on before changing its settings", name)
	}
	norm, err := p.settingsTypes.CheckField(name, key, value)
	if err != nil {
		return fmt.Errorf("editor: plugin %s setting %s: %s", name, key, componentErrorMessage(err))
	}
	// Compare normalized values: game.yaml decodes a whole float such as 2 as an int, and a list as []any.
	if old, set := entry.Settings[key]; set {
		if oldNorm, err := p.settingsTypes.CheckField(name, key, old); err == nil && reflect.DeepEqual(oldNorm, norm) {
			return nil
		}
	}
	stored := pluginSettingYAMLValue(norm)
	return e.EditProject("Set "+name+" setting "+key, func(f *project.File) {
		pe := f.FindPlugin(name)
		if pe.Settings == nil {
			pe.Settings = make(map[string]any)
		}
		pe.Settings[key] = stored
	})
}

// ResetPluginSetting removes the setting key from the plugins: entry of the plugin name in game.yaml, so it takes its default again, as one undoable step that SaveProject writes; a setting game.yaml does not set changes nothing. Unlike SetPluginSetting it works for any key, including one the plugin does not declare or one of a plugin this editor lacks. It returns ErrNoProject without a project and ErrPlaying while playing.
func (e *Editor) ResetPluginSetting(name, key string) error {
	if e.playing {
		return ErrPlaying
	}
	if e.Project == nil {
		return ErrNoProject
	}
	if !e.PluginSettingSet(name, key) {
		return nil
	}
	return e.EditProject("Reset "+name+" setting "+key, func(f *project.File) {
		pe := f.FindPlugin(name)
		delete(pe.Settings, key)
		if len(pe.Settings) == 0 {
			pe.Settings = nil
		}
	})
}

// PluginSettingsError checks the settings game.yaml stores for the registered plugin name against the fields it declares and returns the first problem, by key in byte order, as a *loaderr.Error naming game.yaml and the line and column of the key in it: a key the plugin does not declare, a value of the wrong kind, or one outside its range. It returns nil when the settings are valid, when the plugin is not listed or sets none, and when this editor lacks the plugin, whose settings it keeps unchanged.
func (e *Editor) PluginSettingsError(name string) error {
	if e.Project == nil {
		return nil
	}
	p := e.plugin(name)
	if p == nil {
		return nil
	}
	index := slices.IndexFunc(e.Project.Plugins, func(entry project.Plugin) bool { return entry.Name == name })
	if index < 0 || len(e.Project.Plugins[index].Settings) == 0 {
		return nil
	}
	settings := e.Project.Plugins[index].Settings
	field := loaderr.Path("plugins", index, "settings")
	var lerr *loaderr.Error
	if p.Settings == nil {
		lerr = loaderr.Errorf(field, "remove settings from the plugin's entry", "plugin %q declares no settings", name)
	} else {
		t, _ := p.settingsTypes.Lookup(name)
		for _, k := range slices.Sorted(maps.Keys(settings)) {
			if _, ok := t.Field(k); !ok {
				lerr = loaderr.Errorf(loaderr.Join(field, k), "remove it or use one of the plugin's settings: "+strings.Join(t.FieldNames(), ", "), "plugin %q has no setting %q", name, k)
				break
			}
			if _, err := p.settingsTypes.CheckField(name, k, settings[k]); err != nil {
				lerr = loaderr.Errorf(loaderr.Join(field, k), "set a value the plugin's setting accepts", "plugin %q setting %q: %s", name, k, componentErrorMessage(err))
				break
			}
		}
	}
	if lerr == nil {
		return nil
	}
	return loaderr.Locate(lerr, e.ProjectPath, e.projectText(), "")
}

// projectText returns the text the open project's errors are located in: game.yaml as it is on disk, which is where a setting the editor refuses comes from, or the project in canonical form when the file cannot be read.
func (e *Editor) projectText() []byte {
	if e.ProjectPath != "" {
		if data, err := os.ReadFile(e.ProjectPath); err == nil {
			return data
		}
	}
	data, _ := project.Encode(e.Project)
	return data
}

// componentErrorMessage returns what a sceneformat.ComponentError says is wrong, without the component and field it names, or err's message for any other error.
func componentErrorMessage(err error) string {
	if ce, ok := errors.AsType[*sceneformat.ComponentError](err); ok {
		return ce.Msg
	}
	return err.Error()
}

// pluginSettingYAMLValue converts a normalized setting value to the plain YAML value game.yaml stores and project.Validate accepts.
func pluginSettingYAMLValue(v any) any {
	if list, ok := v.([]string); ok {
		out := make([]any, len(list))
		for i, s := range list {
			out[i] = s
		}
		return out
	}
	return v
}

// PluginSettingsPages returns the names of the plugins the open project lists that have a settings page in Project Settings, in the project's order: each registered plugin that declares settings, and each plugin whose entry holds settings that this editor lacks or that declares none, whose page shows them read-only.
func (e *Editor) PluginSettingsPages() []string {
	if e == nil || e.Project == nil {
		return nil
	}
	var names []string
	for _, entry := range e.Project.Plugins {
		p := e.plugin(entry.Name)
		if (p != nil && p.Settings != nil) || len(entry.Settings) > 0 {
			names = append(names, entry.Name)
		}
	}
	return names
}

// pluginSettingsTitle returns the tab label of the settings page of the plugin name.
func (e *Editor) pluginSettingsTitle(name string) string {
	p := e.plugin(name)
	if p == nil || p.Settings == nil {
		return name
	}
	if title := e.translatePluginText(p, p.Settings.TitleKey, p.Settings.Title); title != "" {
		return title
	}
	return name
}

// pluginSettingsMatch returns the first plugin, in the project's order, whose settings page matches the Settings search query by its title, name, keywords or fields' names and docs, or "" when none does.
func (e *Editor) pluginSettingsMatch(query string) string {
	if strings.TrimSpace(query) == "" {
		return ""
	}
	for _, name := range e.PluginSettingsPages() {
		fields := []string{name, e.pluginSettingsTitle(name)}
		if p := e.plugin(name); p != nil && p.Settings != nil {
			fields = append(fields, p.Settings.Keywords...)
			for _, f := range p.Settings.Fields {
				fields = append(fields, f.Name, e.translatePluginText(p, "", f.Doc))
			}
		}
		if settingsTextMatches(query, fields...) {
			return name
		}
	}
	return ""
}

// psPluginSettingsSection is the Project Settings page of the plugin name: its custom View, a row per field, or, for a plugin this editor lacks, that declares no settings or whose settings it refuses, the entry as read-only YAML.
func psPluginSettingsSection(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], disabled func() bool, name string) core.Node {
	pal := ed.Palette(cx)
	type pageState struct {
		path        string
		registered  bool
		hasSettings bool
		problem     string
	}
	state := core.NewMemo(cx, func() pageState {
		_ = rev.Get()
		s := pageState{path: ed.ProjectPath}
		if p := ed.plugin(name); p != nil {
			s.registered = true
			s.hasSettings = p.Settings != nil
		}
		if err := ed.PluginSettingsError(name); err != nil {
			s.problem = err.Error()
		}
		return s
	})
	return core.View{
		TestID: "project-settings-section-plugin-" + name,
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			psSectionHeading(pal, strings.ToUpper(ed.pluginSettingsTitle(name))),
			core.Dynamic(func(cx *core.Scope) core.Node {
				s := state.Get()
				switch {
				case !s.registered:
					return psPluginSettingsReadOnly(cx, ed, rev, name, ed.T("projectSettings.pluginSettings.missingNote"))
				case !s.hasSettings:
					return psPluginSettingsReadOnly(cx, ed, rev, name, ed.T("projectSettings.pluginSettings.noSettingsNote"))
				case s.problem != "":
					return psPluginSettingsReadOnly(cx, ed, rev, name, s.problem)
				}
				p := ed.plugin(name)
				if p.Settings.View != nil {
					return p.Settings.View(cx, ed, rev)
				}
				rows := make([]core.Node, 0, len(p.Settings.Fields))
				for _, f := range ed.PluginSettingFields(name) {
					rows = append(rows, psPluginSettingRow(cx, ed, rev, p, f, disabled))
				}
				return core.View{Style: core.Style{Gap: 4}, Children: rows}
			}),
		},
	}
}

// psPluginSettingsReadOnly shows note above the plugin's entry in game.yaml as read-only YAML.
func psPluginSettingsReadOnly(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], name, note string) core.Node {
	pal := ed.Palette(cx)
	return core.View{
		Style: core.Style{Gap: 8},
		Children: []core.Node{
			core.Text{
				TestID:  "project-settings-plugin-settings-note-" + name,
				Content: note,
				Style:   core.Style{FontSize: 11.5, Color: pal.Warning.Fg},
			},
			core.Text{
				TestID: "project-settings-plugin-settings-yaml-" + name,
				ContentFunc: func() string {
					_ = rev.Get()
					if ed.Project == nil {
						return ""
					}
					entry := ed.Project.FindPlugin(name)
					if entry == nil {
						return ""
					}
					data, err := yaml.Marshal(map[string]any{"settings": entry.Settings})
					if err != nil {
						return err.Error()
					}
					return strings.TrimSuffix(string(data), "\n")
				},
				Style: core.Style{
					FontFamily:   core.FontMonospace,
					FontSize:     11.5,
					Color:        pal.TextSecondary,
					Padding:      core.Symmetric(8, 12),
					CornerRadius: 8,
					Background:   pal.Panel,
					BorderWidth:  1,
					BorderColor:  pal.Line,
				},
			},
		},
	}
}

// psPluginSettingRow is the generated row of one setting field: its control, a reset button while game.yaml sets it, and the error of a refused edit.
func psPluginSettingRow(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], p *Plugin, f sceneformat.Field, disabled func() bool) core.Node {
	pal := ed.Palette(cx)
	name := p.Name
	testID := "project-settings-plugin-setting-" + name + "-" + f.Name
	errMsg := core.NewSignal(cx, "")
	synced := core.NewMemo(cx, func() string {
		_ = rev.Get()
		v, _ := ed.PluginSetting(name, f.Name)
		return fmt.Sprintf("%s\x00%v", ed.ProjectPath, v)
	})
	cx.Effect(func() {
		_ = synced.Get()
		errMsg.Set("")
	})
	get := func() any {
		_ = rev.Get()
		v, _ := ed.PluginSetting(name, f.Name)
		return v
	}
	set := func(v any) {
		if err := ed.SetPluginSetting(name, f.Name, v); err != nil {
			errMsg.Set(err.Error())
			ed.report(err)
			return
		}
		errMsg.Set("")
	}
	var control core.Node
	if (f.Kind == sceneformat.FieldString && len(f.Enum) == 0) || f.Kind == sceneformat.FieldColor {
		control = psPluginSettingText(cx, ed, rev, testID, f.Name, disabled, errMsg, get, set)
	} else {
		control = registeredFieldControlFor(ed, testID, f.Name, f, disabled, get, set)
	}
	reset := core.Show{
		When: func() bool {
			_ = rev.Get()
			return ed.PluginSettingSet(name, f.Name)
		},
		Then: func(cx *core.Scope) core.Node {
			return settingsSpecButton(pal, testID+"-reset", ed.T("projectSettings.pluginSettings.reset"), ed.T("projectSettings.pluginSettings.resetLabel", l10n.Param("name", f.Name)), false, disabled, func() {
				if err := ed.ResetPluginSetting(name, f.Name); err != nil {
					errMsg.Set(err.Error())
					ed.report(err)
					return
				}
				errMsg.Set("")
			})
		},
	}
	footer := core.View{
		Style:    core.Style{Gap: 4},
		Children: []core.Node{reset, psErrorText(pal, testID+"-error", errMsg)},
	}
	return settingsRow(pal, ed, "", f.Name, ed.translatePluginText(p, "", f.Doc), core.View{
		Style:    core.Style{Width: core.Pt(260)},
		Children: []core.Node{control},
	}, policyYouOnly, footer)
}

// psPluginSettingText is a text field that commits its draft on submit or blur, as one undoable step, rather than on every keystroke.
func psPluginSettingText(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], testID, label string, disabled func() bool, errMsg *core.Signal[string], get func() any, set func(any)) core.Node {
	read := func() string {
		s, _ := get().(string)
		return s
	}
	draft := core.NewSignal(cx, core.Untracked(cx, read))
	dirty := core.NewSignal(cx, false)
	commit := func(text string) {
		dirty.Set(false)
		set(text)
		if errMsg.Get() == "" {
			draft.Set(read())
		}
	}
	return ui.Input{
		TestID:   testID,
		Label:    label,
		Disabled: disabled,
		Invalid:  func() bool { return errMsg.Get() != "" },
		Value: func() string {
			_ = rev.Get()
			if dirty.Get() || errMsg.Get() != "" {
				return draft.Get()
			}
			return read()
		},
		OnFocus: func() {
			if !dirty.Get() && errMsg.Get() == "" {
				draft.Set(read())
			}
		},
		OnChange: func(text string) {
			draft.Set(text)
			dirty.Set(true)
			errMsg.Set("")
		},
		OnSubmit: func(text string) {
			draft.Set(text)
			commit(text)
		},
		OnBlur: func() {
			if dirty.Get() {
				commit(draft.Get())
			}
		},
	}
}
