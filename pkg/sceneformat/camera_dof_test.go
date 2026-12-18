package sceneformat_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func cameraDOFScene(camera, dof string) []byte {
	return []byte("version: 4\nlayers:\n  - name: a\n    objects:\n      - id: subject\n      - id: c\n        camera:\n" + camera + "          dof:\n" + dof)
}

func TestCameraPhysicalDOFRoundTrip(t *testing.T) {
	data := cameraDOFScene("          focalLength: 85\n", "            fStop: 2.8\n            focusObject: subject\n")
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	dof := doc.Layers[0].Objects[1].Camera.DOF
	if dof.FStop != 2.8 || dof.FocusObject != "subject" {
		t.Fatalf("physical dof fields not decoded: %+v", dof)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	again, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	out2, err := sceneformat.Encode(again)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, out2) || !strings.Contains(string(out), "fStop: 2.8") || !strings.Contains(string(out), "focusObject: subject") {
		t.Fatalf("round trip changed output:\n%s\n---\n%s", out, out2)
	}
}

func TestCameraPhysicalDOFValidation(t *testing.T) {
	cases := []struct {
		name, camera, dof, want string
	}{
		{"fstop_negative", "", "            fStop: -2\n", "fStop -2 must be finite and non-negative"},
		{"fstop_nan", "", "            fStop: .nan\n", "fStop NaN must be finite and non-negative"},
		{"fstop_and_range", "", "            fStop: 2\n            focusRange: 1\n", "fStop and focusRange are mutually exclusive"},
		{"fstop_and_max_blur", "", "            fStop: 2\n            maxBlur: 4\n", "fStop and maxBlur are mutually exclusive"},
		{"fstop_ortho", "          projection: orthographic\n", "            fStop: 2\n", "orthographic camera cannot set depth-of-field fStop"},
		{"object_and_distance", "", "            focusObject: subject\n            focusDistance: 3\n", "focusObject and focusDistance are mutually exclusive"},
		{"unknown_object", "", "            focusObject: ghost\n            maxBlur: 4\n", `focusObject "ghost" names no object of the scene`},
		{"unknown_field", "", "            aperture: 2\n", "aperture"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse(cameraDOFScene(tc.camera, tc.dof))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want substring %q", err, tc.want)
			}
		})
	}
	if _, err := sceneformat.Parse(cameraDOFScene("", "            focusObject: subject\n            maxBlur: 4\n            focusRange: 1\n")); err != nil {
		t.Fatalf("practical dof with focusObject: %v", err)
	}
}

func TestCameraFocusObjectPrefixedWhenInstanced(t *testing.T) {
	base, err := sceneformat.Parse(cameraDOFScene("", "            fStop: 2\n            focusObject: subject\n"))
	if err != nil {
		t.Fatal(err)
	}
	host := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "shot", Scene: "base.scene.yaml"}}}}}
	resolved, err := sceneformat.Resolve(host, smokeMapScenes{"base.scene.yaml": base})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got := resolved.Layers[0].Objects[0].Children[1].Camera.DOF.FocusObject; got != "shot/subject" {
		t.Fatalf("instanced focusObject = %q, want shot/subject", got)
	}
	if base.Layers[0].Objects[1].Camera.DOF.FocusObject != "subject" {
		t.Fatal("Resolve rewrote the instanced scene's own focusObject")
	}
	if err := sceneformat.Validate(resolved); err != nil {
		t.Fatalf("Validate(resolved): %v", err)
	}
}
