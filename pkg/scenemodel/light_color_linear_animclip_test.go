package scenemodel_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func TestBindAnimClipLightColorReplacesAndRestoresColorLinear(t *testing.T) {
	linear := [3]float32{0.8123, 0.4417, 0.1009}
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name:    "main",
			Objects: []sceneformat.ObjectDoc{{ID: "lamp", Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, ColorLinear: &linear}}},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	clip := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{{Target: "lamp", Property: animclip.PropertyLightColor, Colors: []resource.ColorKey{{Time: 0, Color: "#000000"}, {Time: 1, Color: "#ff0000"}}}},
	}
	p, err := animclip.NewPlayer(clip, nil, scenemodel.BindAnimClip(built, "lamp"))
	if err != nil {
		t.Fatalf("NewPlayer(BindAnimClip): %v", err)
	}
	p.CaptureBaseline()
	p.Seek(time.Second)
	l := &built.Lights[0].Doc
	if l.Color != "#ff0000" || l.ColorLinear != nil {
		t.Fatalf("animated light color = %q, colorLinear = %v; want #ff0000 and nil so the animation is not hidden", l.Color, l.ColorLinear)
	}
	p.RestoreBaseline()
	l = &built.Lights[0].Doc
	if l.Color != "" || l.ColorLinear == nil || *l.ColorLinear != linear {
		t.Fatalf("restored light color = %q, colorLinear = %v; want empty and %v", l.Color, l.ColorLinear, linear)
	}
}
