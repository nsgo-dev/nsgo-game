package project_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func TestTagsSectionRoundTripAndPathRefs(t *testing.T) {
	src := `version: 2
name: Tag Game
id: dev.example.taggame
appVersion: 0.1.0
window:
  width: 640
  height: 360
tags:
  file: data/tags.yaml
`
	f, err := project.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if f.Tags == nil || f.Tags.File != "data/tags.yaml" {
		t.Fatalf("Tags = %+v, want data/tags.yaml", f.Tags)
	}
	cl := f.Clone()
	cl.Tags.File = "other.yaml"
	if f.Tags.File != "data/tags.yaml" {
		t.Fatal("Clone shared Tags pointer")
	}
	out, err := project.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(out) != src {
		t.Fatalf("Encode mismatch:\n--- got ---\n%s\n--- want ---\n%s", out, src)
	}
	refs, err := project.PathRefs([]byte(src))
	if err != nil {
		t.Fatalf("PathRefs: %v", err)
	}
	if len(refs) != 1 || refs[0].Field != project.FieldTagsFile || refs[0].Node.Value != "data/tags.yaml" {
		t.Fatalf("PathRefs = %+v, want single FieldTagsFile", refs)
	}

	// Reject non-YAML or invalid relative paths.
	for _, bad := range []string{"../tags.yaml", "data/tags.txt", "", "."} {
		badYAML := "version: 2\nname: Tag Game\nid: dev.example.taggame\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\ntags:\n  file: " + bad + "\n"
		if _, err := project.Parse([]byte(badYAML)); err == nil {
			t.Errorf("expected error for tags.file %q", bad)
		}
	}
}
