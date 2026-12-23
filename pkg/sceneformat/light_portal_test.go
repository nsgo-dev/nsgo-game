package sceneformat_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestLightPortal(t *testing.T) {
	doc := parseShapeLight(t, "area", "portal: true")
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	again, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("portal: true\n")) || !again.Layers[0].Objects[0].Light.Portal || !doc.Clone().Layers[0].Objects[0].Light.Portal {
		t.Fatalf("encoded light lost its portal:\n%s", out)
	}
	out2, err := sceneformat.Encode(again)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, out2) {
		t.Fatalf("second round trip changed the output:\n%s\nvs\n%s", out, out2)
	}
	plain := parseShapeLight(t, "area", "")
	if out, err := sceneformat.Encode(plain); err != nil || bytes.Contains(out, []byte("portal")) {
		t.Fatalf("a light without portal wrote one (error %v):\n%s", err, out)
	}
	if sceneformat.LightmapSceneHash(parseShapeLight(t, "area", "portal: false")) != sceneformat.LightmapSceneHash(plain) {
		t.Error("portal: false changed the lightmap hash")
	}
	if sceneformat.LightmapSceneHash(doc) == sceneformat.LightmapSceneHash(plain) {
		t.Error("portal: true, which turns a baked light off, did not change the lightmap hash")
	}
	for _, kind := range []string{"point", "spot", "directional"} {
		_, err := sceneformat.Parse(shapeLightScene(kind, "portal: true"))
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) || strings.Join(fe.Path, ".") != "layers.0.objects.0.light.portal" || !strings.Contains(err.Error(), "cannot set portal") {
			t.Errorf("%s light with portal: Parse error = %v, want a FieldError on portal", kind, err)
		}
	}
	for _, shape := range []string{"tube", "sphere"} {
		_, err := sceneformat.Parse(shapeLightScene("area", "shape: "+shape+", portal: true"))
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) || !strings.Contains(err.Error(), "flat opening") {
			t.Errorf("%s portal: Parse error = %v, want a FieldError on portal", shape, err)
		}
	}
	res, err := sceneformat.Merge(plain, doc, parseShapeLight(t, "area", "color: '#ffeedd'"))
	if err != nil {
		t.Fatal(err)
	}
	if l := res.Doc.Layers[0].Objects[0].Light; res.HasConflicts() || !l.Portal || l.Color != "#ffeedd" {
		t.Errorf("merged light %+v, conflicts %v", l, res.Conflicts)
	}
}
