package sceneformat_test

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// TestMergeStringSliceConflictsNameTheirLayerAndObject checks that a conflict on a string list field of a layer or object (visibilityLayers, dataLayers) names the layer or object it belongs to, as every other field conflict does, so a resolver can find where to copy the chosen side.
func TestMergeStringSliceConflictsNameTheirLayerAndObject(t *testing.T) {
	parse := func(layerVis, objVis, objData string) *sceneformat.SceneDoc {
		t.Helper()
		doc, err := sceneformat.Parse(fmt.Appendf(nil, `version: %d
name: level
dataLayers:
  - name: a
  - name: b
layers:
  - name: world
    visibilityLayers: [%s]
    objects:
      - id: crate
        visibilityLayers: [%s]
        dataLayers: [%s]
`, sceneformat.CurrentVersion, layerVis, objVis, objData))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		return doc
	}
	res, err := sceneformat.Merge(parse("base", "base", "a"), parse("mine", "mine", "b"), parse("theirs", "theirs", "a, b"))
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	got := map[string]sceneformat.MergeConflict{}
	for _, c := range res.Conflicts {
		got[c.Scope+":"+c.Field] = c
	}
	for key, want := range map[string]sceneformat.MergeConflict{
		"layer:visibilityLayers":  {Layer: "world"},
		"object:visibilityLayers": {Object: "crate"},
		"object:dataLayers":       {Object: "crate"},
	} {
		c, ok := got[key]
		if !ok {
			t.Errorf("no %s conflict among %v", key, res.Conflicts)
			continue
		}
		if (want.Layer != "" && c.Layer != want.Layer) || c.Object != want.Object {
			t.Errorf("%s conflict names layer %q object %q, want layer %q object %q", key, c.Layer, c.Object, want.Layer, want.Object)
		}
	}
}
