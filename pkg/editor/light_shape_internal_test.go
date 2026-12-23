package editor

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// TestLightKindSwitchClearsShapeFields checks that picking another light kind in the inspector drops a radius, spread or portal the new kind refuses, so the edit is accepted, and that point and spot lights keep a shared radius.
func TestLightKindSwitchClearsShapeFields(t *testing.T) {
	for _, c := range []struct {
		from, to sceneformat.LightKind
		radius   float32
	}{
		{sceneformat.LightPoint, sceneformat.LightSpot, 0.5},
		{sceneformat.LightSpot, sceneformat.LightPoint, 0.5},
		{sceneformat.LightPoint, sceneformat.LightDirectional, 0},
		{sceneformat.LightSpot, sceneformat.LightArea, 0},
		{sceneformat.LightArea, sceneformat.LightPoint, 0},
		{sceneformat.LightArea, sceneformat.LightSpot, 0},
		{sceneformat.LightArea, sceneformat.LightDirectional, 0},
	} {
		light := &sceneformat.LightDoc{Kind: c.from, Radius: 0.5}
		if c.from == sceneformat.LightArea {
			light = &sceneformat.LightDoc{Kind: c.from, Size: [2]float32{1, 1}, Spread: sceneformat.Float32(60), Portal: true}
		}
		ed, err := New(&sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "lamp", Light: light}}}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var kind ui.Select[string]
		light3DInspectorFields(ed, nil, "lamp", func() bool { return false }, func(_ string, n core.Node) core.Node {
			if sel, ok := n.(ui.Select[string]); ok && sel.TestID == "inspector-light-kind" {
				kind = sel
			}
			return n
		})
		if kind.OnChange == nil {
			t.Fatal("the inspector has no light kind select")
		}
		kind.OnChange(string(c.to))
		o, _ := ed.FindResolvedObject("lamp")
		if l := o.Light; l.Kind != c.to || l.Radius != c.radius || l.Spread != nil || l.Portal {
			t.Errorf("%s to %s: light is %+v, want radius %v and no spread or portal", c.from, c.to, *l, c.radius)
		}
	}
}

// TestApplyLightConflictShape checks that resolving a light.radius, light.spread or light.portal conflict copies that field alone.
func TestApplyLightConflictShape(t *testing.T) {
	dst := &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Range: 4, Radius: 0.1}
	if err := sceneformat.ApplyConflictPath(dst, &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Range: 9, Radius: 0.5}, "radius"); err != nil {
		t.Fatal(err)
	}
	if dst.Radius != 0.5 || dst.Range != 4 {
		t.Errorf("after taking radius: %+v", dst)
	}
	src := &sceneformat.LightDoc{Kind: sceneformat.LightArea, Size: [2]float32{3, 3}, Spread: sceneformat.Float32(40), Portal: true}
	dst = &sceneformat.LightDoc{Kind: sceneformat.LightArea, Size: [2]float32{1, 1}}
	if err := sceneformat.ApplyConflictPath(dst, src, "spread"); err != nil {
		t.Fatal(err)
	}
	if dst.EffectiveSpread() != 40 || dst.Spread == src.Spread || dst.Size != [2]float32{1, 1} || dst.Portal {
		t.Errorf("after taking spread: %+v", dst)
	}
	if err := sceneformat.ApplyConflictPath(dst, src, "portal"); err != nil {
		t.Fatal(err)
	}
	if !dst.Portal || dst.Size != [2]float32{1, 1} {
		t.Errorf("after taking portal: %+v", dst)
	}
}
