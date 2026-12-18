package assetcheck_test

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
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

// TestCheckComposedSceneLitDecalLimitWarning covers the lit decal limit on a scene that instances other scenes: Build lights the decals of the resolved scene, so decals the instances bring count, and the warning goes on the instance, or the override, that brings the first decal past the limit.
func TestCheckComposedSceneLitDecalLimitWarning(t *testing.T) {
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	check := func(prefab, main string) *assetcheck.Report {
		t.Helper()
		rep, err := assetcheck.Check(fstest.MapFS{
			"fx/mark.png":            {Data: img.Bytes()},
			"scenes/p.scene.yaml":    {Data: []byte(prefab)},
			"scenes/main.scene.yaml": {Data: []byte(main)},
		})
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		return rep
	}
	wantOne := func(rep *assetcheck.Report, main, object, field string, lit int) {
		t.Helper()
		if len(rep.Problems) != 1 {
			t.Fatalf("got %d problems, want 1: %+v", len(rep.Problems), rep.Problems)
		}
		p := rep.Problems[0]
		if p.File != "scenes/main.scene.yaml" {
			t.Errorf("File = %q, want the composing scene", p.File)
		}
		if p.Object != object {
			t.Errorf("Object = %q, want %q", p.Object, object)
		}
		lines := strings.Split(main, "\n")
		if p.Line <= 0 || p.Line > len(lines) || !strings.Contains(lines[p.Line-1], field) {
			t.Errorf("Line %d does not point at a %q line of the composing scene", p.Line, field)
		}
		for _, want := range []string{"warning:", fmt.Sprintf("%d lit decals", lit), fmt.Sprintf("%d drawn unlit", lit-scenemodel.MaxLitDecals)} {
			if !strings.Contains(p.Message, want) {
				t.Errorf("Message = %q, want substring %q", p.Message, want)
			}
		}
	}

	const twice = "version: 4\nname: Main\nlayers:\n  - name: world\n    objects:\n      - id: a\n        scene: scenes/p.scene.yaml\n      - id: b\n        scene: scenes/p.scene.yaml\n"
	if rep := check(decalsSceneYAML(scenemodel.MaxLitDecals/2, 0), twice); !rep.OK() {
		t.Fatalf("two instances of %d lit decals each should pass, got: %+v", scenemodel.MaxLitDecals/2, rep.Problems)
	}
	wantOne(check(decalsSceneYAML(40, 0), twice), twice, "b", "scene:", 80)

	// An override that turns an instanced unlit decal lit brings it past the limit.
	const relit = "version: 4\nname: Main\nlayers:\n  - name: world\n    objects:\n      - id: a\n        scene: scenes/p.scene.yaml\n        overrides:\n          glow_00:\n            decal:\n              texture: fx/mark.png\n"
	wantOne(check(decalsSceneYAML(scenemodel.MaxLitDecals, 1), relit), relit, "a/glow_00", "glow_00:", scenemodel.MaxLitDecals+1)
}
