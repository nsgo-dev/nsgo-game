package editor_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
)

// commandIDs returns the IDs of the registered commands that start with prefix, sorted.
func commandIDs(ed *editor.Editor, prefix string) []string {
	var ids []string
	for _, c := range ed.Commands() {
		if strings.HasPrefix(c.ID, prefix) {
			ids = append(ids, c.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

func TestReplacePluginSwapsContributionsAndKeepsHistory(t *testing.T) {
	ed := newTestEditor(t)
	var log []string
	version := func(v string, cmds ...string) editor.Plugin {
		p := editor.Plugin{
			Name:      "swap",
			API:       gameplugin.APIVersion,
			OnEnable:  func(*editor.Editor) error { log = append(log, "+"+v); return nil },
			OnDisable: func(*editor.Editor) { log = append(log, "-"+v) },
		}
		for _, id := range cmds {
			p.Commands = append(p.Commands, editor.PluginCommand{ID: id, Label: id, Run: func(*editor.Editor) error {
				log = append(log, v+":"+id)
				return nil
			}})
		}
		return p
	}
	if err := ed.ReplacePlugin(version("v1")); err == nil {
		t.Fatal("ReplacePlugin of an unregistered plugin succeeded")
	}
	if err := ed.RegisterPlugin(version("v1", "keep", "gone")); err != nil {
		t.Fatal(err)
	}
	if err := ed.RegisterPlugin(editor.Plugin{Name: "other", API: gameplugin.APIVersion}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(writePluginProject(t, "swap", "other")); err != nil {
		t.Fatal(err)
	}
	if err := ed.MoveObject("hero", 12, 34); err != nil {
		t.Fatal(err)
	}
	undoBefore := ed.History.Len()

	log = nil
	if err := ed.ReplacePlugin(version("v2", "keep", "new")); err != nil {
		t.Fatal(err)
	}
	if want := []string{"-v1", "+v2"}; !reflect.DeepEqual(log, want) {
		t.Fatalf("lifecycle = %v, want %v", log, want)
	}
	if got, want := commandIDs(ed, "plugin.swap."), []string{"plugin.swap.keep", "plugin.swap.new"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	if got := ed.RegisteredPlugins(); !reflect.DeepEqual(got, []string{"swap", "other"}) {
		t.Fatalf("RegisteredPlugins = %v, want the replaced plugin in its place", got)
	}
	if got := ed.ActivePlugins(); !reflect.DeepEqual(got, []string{"swap", "other"}) {
		t.Fatalf("ActivePlugins = %v", got)
	}
	log = nil
	if err := ed.ExecuteCommand("plugin.swap.keep"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"v2:keep"}; !reflect.DeepEqual(log, want) {
		t.Fatalf("command ran %v, want %v", log, want)
	}
	if ed.History.Len() != undoBefore || !ed.Undo() {
		t.Fatalf("history changed across the replace: %d entries, want %d", ed.History.Len(), undoBefore)
	}

	// A version the editor refuses leaves the running one as it was.
	bad := version("v3", "keep")
	bad.Panels = []editor.Panel{{ID: "p"}}
	log = nil
	if err := ed.ReplacePlugin(bad); err == nil {
		t.Fatal("ReplacePlugin accepted a panel without a title")
	}
	if len(log) != 0 {
		t.Fatalf("a refused replace ran lifecycle hooks: %v", log)
	}
	if got, want := commandIDs(ed, "plugin.swap."), []string{"plugin.swap.keep", "plugin.swap.new"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands after a refused replace = %v, want %v", got, want)
	}
}

func TestSuspendPluginTurnsItOffUntilReplaced(t *testing.T) {
	ed := newTestEditor(t)
	var log []string
	plugin := func(v string) editor.Plugin {
		return editor.Plugin{
			Name:      "flaky",
			API:       gameplugin.APIVersion,
			OnEnable:  func(*editor.Editor) error { log = append(log, "+"+v); return nil },
			OnDisable: func(*editor.Editor) { log = append(log, "-"+v) },
			Commands:  []editor.PluginCommand{{ID: "go", Label: "Go", Run: func(*editor.Editor) error { return nil }}},
		}
	}
	if err := ed.RegisterPlugin(plugin("v1")); err != nil {
		t.Fatal(err)
	}
	dir := writePluginProject(t, "flaky")
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.SuspendPlugin("flaky", nil)
	ed.SuspendPlugin("unknown", errors.New("ignored"))
	if !ed.PluginEnabled("flaky") {
		t.Fatal("a nil error or an unknown name suspended the plugin")
	}

	log = nil
	ed.SuspendPlugin("flaky", errors.New("script threw"))
	if ed.PluginEnabled("flaky") {
		t.Fatal("the suspended plugin is still on")
	}
	if want := []string{"-v1"}; !reflect.DeepEqual(log, want) {
		t.Fatalf("lifecycle = %v, want %v", log, want)
	}
	if !strings.Contains(ed.Status, "script threw") {
		t.Fatalf("Status = %q, want the error", ed.Status)
	}
	if err := ed.ExecuteCommand("plugin.flaky.go"); err == nil {
		t.Fatal("the suspended plugin's command still runs")
	}
	if got := ed.Project.FindPlugin("flaky"); got == nil {
		t.Fatal("suspending the plugin removed it from game.yaml")
	}

	log = nil
	if err := ed.ReplacePlugin(plugin("v2")); err != nil {
		t.Fatal(err)
	}
	if !ed.PluginEnabled("flaky") {
		t.Fatal("ReplacePlugin did not try the suspended plugin again")
	}
	if want := []string{"+v2"}; !reflect.DeepEqual(log, want) {
		t.Fatalf("lifecycle = %v, want %v", log, want)
	}
}
