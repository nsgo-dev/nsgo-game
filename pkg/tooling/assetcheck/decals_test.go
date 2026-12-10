package assetcheck_test

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/game/pkg/tooling/assetcheck"
)

// decalsSceneYAML writes a scene with the given numbers of lit decals and of decals marked unlit, and a hidden lit decal, which the lit decal limit does not count.
func decalsSceneYAML(lit, unlit int) string {
	var b strings.Builder
	b.WriteString("version: 4\nname: Decals\nlayers:\n  - name: world\n    objects:\n")
	for i := range lit {
		fmt.Fprintf(&b, "      - id: mark_%02d\n        posZ: %d\n        decal:\n          texture: fx/mark.png\n", i, -i)
	}
	for i := range unlit {
		fmt.Fprintf(&b, "      - id: glow_%02d\n        decal:\n          texture: fx/mark.png\n          unlit: true\n", i)
	}
	b.WriteString("      - id: hidden\n        visible: false\n        decal:\n          texture: fx/mark.png\n")
	return b.String()
}

func TestCheckSceneLitDecalLimitWarning(t *testing.T) {
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	check := func(yaml string) *assetcheck.Report {
		t.Helper()
		rep, err := assetcheck.Check(fstest.MapFS{
			"fx/mark.png":            {Data: img.Bytes()},
			"scenes/main.scene.yaml": {Data: []byte(yaml)},
		})
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		return rep
	}
	if rep := check(decalsSceneYAML(scenemodel.MaxLitDecals, 3)); !rep.OK() {
		t.Fatalf("%d lit decals with unlit and hidden ones should pass, got: %+v", scenemodel.MaxLitDecals, rep.Problems)
	}

	yaml := decalsSceneYAML(scenemodel.MaxLitDecals+2, 3)
	rep := check(yaml)
	if len(rep.Problems) != 1 {
		t.Fatalf("got %d problems, want 1: %+v", len(rep.Problems), rep.Problems)
	}
	p := rep.Problems[0]
	if want := fmt.Sprintf("mark_%02d", scenemodel.MaxLitDecals); p.Object != want {
		t.Errorf("Object = %q, want the first decal past the limit, %s", p.Object, want)
	}
	lines := strings.Split(yaml, "\n")
	if p.Line <= 0 || p.Line > len(lines) || !strings.Contains(lines[p.Line-1], "decal:") {
		t.Errorf("Line %d does not point at %s's decal field", p.Line, p.Object)
	}
	for _, want := range []string{"warning:", fmt.Sprintf("%d lit decals", scenemodel.MaxLitDecals+2), fmt.Sprintf("%d-decal limit", scenemodel.MaxLitDecals), "2 drawn unlit"} {
		if !strings.Contains(p.Message, want) {
			t.Errorf("Message = %q, want substring %q", p.Message, want)
		}
	}
}
