package editor

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// csgCombinerFixture is a CSG combiner with one primitive child, the shape whose child-less YAML the merge Custom editor and the review hand edit show.
func csgCombinerFixture() *sceneformat.ObjectDoc {
	return &sceneformat.ObjectDoc{
		ID:       "c",
		CSG:      &sceneformat.CSGDoc{Op: "union"},
		Children: []sceneformat.ObjectDoc{{ID: "a", CSG: &sceneformat.CSGDoc{Shape: "box", Size: [3]float32{1, 1, 1}}}},
	}
}

func TestMergeCustomYAMLKeepsACSGCombinersLeftOutChildren(t *testing.T) {
	obj := csgCombinerFixture()
	mergedDoc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{*obj}}}}
	item := &MergeConflictItem{ObjectID: "c", Scope: "object", MineObj: obj}

	raw := initialCustomYAMLForItem(item, mergedDoc)
	got, deleted, err := parseCustomObjectYAML(item, raw, mergedDoc, sceneformat.ParseOptions{})
	if err != nil || deleted {
		t.Fatalf("parseCustomObjectYAML(unchanged Custom YAML %q) = deleted %v, %v", raw, deleted, err)
	}
	if len(got.Children) != 1 || got.Children[0].ID != "a" {
		t.Fatalf("children = %+v, want the merged object's child a", got.Children)
	}
}

func TestReviewHandEditKeepsACSGCombinersLeftOutChildren(t *testing.T) {
	obj := csgCombinerFixture()
	raw := encodeReviewObjectYAML(obj)
	got, yamlErr := parseReviewObjectYAML(raw, 10, "c", obj, sceneformat.ParseOptions{})
	if yamlErr != nil {
		t.Fatalf("parseReviewObjectYAML(unchanged base YAML %q): %+v", raw, yamlErr)
	}
	if len(got.Children) != 1 || got.Children[0].ID != "a" {
		t.Fatalf("children = %+v, want the base object's child a", got.Children)
	}
}
