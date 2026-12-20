package editor_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// snippetRegistry registers the components the merge and review fixtures use, plus health, whose misspelled field each surface must refuse.
func snippetRegistry(t *testing.T) *sceneformat.ComponentRegistry {
	t.Helper()
	reg := sceneformat.NewComponentRegistry()
	for _, ct := range []sceneformat.ComponentType{
		{Name: "trigger", Fields: []sceneformat.Field{{Name: "kind", Kind: sceneformat.FieldString}}},
		{Name: "patrol", Fields: []sceneformat.Field{{Name: "from", Kind: sceneformat.FieldFloat}, {Name: "to", Kind: sceneformat.FieldFloat}, {Name: "speed", Kind: sceneformat.FieldFloat}}},
		{Name: "health", Fields: []sceneformat.Field{{Name: "max", Kind: sceneformat.FieldInt, Default: 3}}},
	} {
		if err := reg.Register(ct); err != nil {
			t.Fatalf("register %s: %v", ct.Name, err)
		}
	}
	return reg
}

func wantComponentError(t *testing.T, surface string, err error) {
	t.Helper()
	var ce *sceneformat.ComponentError
	if !errors.As(err, &ce) || ce.Component != "health" || ce.Field != "maxx" {
		t.Fatalf("%s: got %T %v, want a *ComponentError for health.maxx", surface, err, err)
	}
}

func TestMergeCustomAndAgentSuggestionRefuseUnregisteredComponentFields(t *testing.T) {
	repoDir, _, _ := setupConflictedGitProject(t)
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(repoDir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	if err := ed.SetComponentRegistry(snippetRegistry(t)); err != nil {
		t.Fatalf("SetComponentRegistry: %v", err)
	}

	bad := "id: door\ncomponents:\n  health:\n    maxx: 5\n"
	wantComponentError(t, "merge Custom", ed.ApplyMergeCustomYAML("door", bad))
	wantComponentError(t, "agent merge suggestion", ed.SetMergeAgentSuggestion("door", editor.MergeSuggestion{YAML: bad, Reason: "health"}))

	if err := ed.ApplyMergeCustomYAML("door", "- id: door\n  x: 590\n  components:\n    trigger:\n      kind: exit\n    health:\n      max: 5\n"); err != nil {
		t.Fatalf("ApplyMergeCustomYAML with registered fields: %v", err)
	}
}

func TestReviewHandEditRefusesUnregisteredComponentFieldsOnItsLine(t *testing.T) {
	ed, _ := newReviewConflictFixture(t)
	if err := ed.SetComponentRegistry(snippetRegistry(t)); err != nil {
		t.Fatalf("SetComponentRegistry: %v", err)
	}
	startReviewConflictTurn(t, ed)
	if err := ed.BeginReviewYAMLEdit("slime_03"); err != nil {
		t.Fatal(err)
	}
	baseYAML := findSnapChange(ed.ReviewStatus(), "slime_03").HandEditYAML

	if err := ed.SetReviewYAMLDraft("slime_03", baseYAML+"\n    components:\n      health:\n        maxx: 5"); err == nil {
		t.Fatal("expected the misspelled component field to be refused")
	}
	yamlErr := findSnapChange(ed.ReviewStatus(), "slime_03").YAMLError
	if want := len(strings.Split(baseYAML, "\n")) + 3; yamlErr == nil || yamlErr.LocalLine != want || !strings.Contains(yamlErr.Message, "maxx") {
		t.Fatalf("YAMLError = %+v, want local line %d naming maxx", yamlErr, want)
	}
	if err := ed.SetReviewYAMLDraft("slime_03", baseYAML+"\n    components:\n      health:\n        max: 5"); err != nil {
		t.Fatalf("registered component field refused: %v", err)
	}
}

func TestPasteObjectYAMLAcceptsTheSequenceFormAndChecksComponents(t *testing.T) {
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenYAML([]byte("version: 3\nname: Paste\nlayers:\n  - name: main\n    objects:\n      - id: hero\n")); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetComponentRegistry(snippetRegistry(t)); err != nil {
		t.Fatalf("SetComponentRegistry: %v", err)
	}

	_, err = ed.PasteObjectYAML("id: door\ncomponents:\n  health:\n    maxx: 5\n", "main")
	wantComponentError(t, "Paste", err)

	id, err := ed.PasteObjectYAML("- id: door\n  x: 5\n  components:\n    health:\n      max: 5\n", "main")
	if err != nil {
		t.Fatalf("PasteObjectYAML(- id: door): %v", err)
	}
	if obj, _, _ := ed.FindObject(id); obj == nil || obj.X != 5 {
		t.Fatalf("pasted object %q = %+v, want x 5", id, obj)
	}
}
