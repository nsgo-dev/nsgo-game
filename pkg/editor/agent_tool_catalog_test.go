package editor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
)

// Every tool editormcp registers is in the built-in agent's catalog; a missing one would bypass the per-task allowlists and be offered to every task kind.
func TestBuiltInToolCatalogCoversEditorMCPTools(t *testing.T) {
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() { _ = srv.Close() })

	tools := srv.Tools()
	if len(tools) == 0 {
		t.Fatal("editormcp registered no tools")
	}
	for _, tool := range tools {
		if !editor.IsKnownBuiltInEditorTool(tool.Name) {
			t.Errorf("editormcp tool %q is not in knownBuiltInEditorTools (pkg/editor/agent_builtin.go); add it there and to the taskAllowedBuiltInTools kinds that need it", tool.Name)
		}
	}
}

// The asset creation tools are trimmed from the task kinds with an allowlist, while the visual log tools stay for Playtest and Problems.
func TestRestrictedTaskKindsTrimAssetCreationTools(t *testing.T) {
	creates := []string{editormcp.ToolRigCreate, editormcp.ToolTilesetCreate, editormcp.ToolGridMapCreate}
	visualLog := []string{editormcp.ToolVisualLogQuery, editormcp.ToolVisualLogScrub}
	var specs []editor.AgentToolSpec
	for _, name := range append(append([]string{}, creates...), visualLog...) {
		specs = append(specs, editor.AgentToolSpec{Name: name})
	}
	specs = append(specs, editor.AgentToolSpec{Name: "custom_plugin_tool"})

	for _, task := range []editor.AgentTaskKind{editor.AgentTaskAskInPlace, editor.AgentTaskPlaytest, editor.AgentTaskProblems, editor.AgentTaskArtSound} {
		got := map[string]bool{}
		for _, spec := range editor.FilterToolSpecsForTask(specs, task) {
			got[spec.Name] = true
		}
		for _, name := range creates {
			if got[name] {
				t.Errorf("%s: %s offered, want trimmed", task, name)
			}
		}
		wantVisualLog := task == editor.AgentTaskPlaytest || task == editor.AgentTaskProblems
		for _, name := range visualLog {
			if got[name] != wantVisualLog {
				t.Errorf("%s: %s offered = %v, want %v", task, name, got[name], wantVisualLog)
			}
		}
		if !got["custom_plugin_tool"] {
			t.Errorf("%s: custom_plugin_tool trimmed, want kept", task)
		}
	}

	got := map[string]bool{}
	for _, spec := range editor.FilterToolSpecsForTask(specs, editor.AgentTaskSceneEdit) {
		got[spec.Name] = true
	}
	for _, name := range creates {
		if !got[name] {
			t.Errorf("%s: %s trimmed, want offered", editor.AgentTaskSceneEdit, name)
		}
	}
}
