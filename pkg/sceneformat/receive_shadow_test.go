package sceneformat_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestObjectDocReceiveShadowRoundTripAndValidation(t *testing.T) {
	src := `version: 4
name: ReceiveShadowTest
layers:
  - name: world
    objects:
      - id: default_obj
        mesh: box
      - id: no_shadow_obj
        mesh: box
        receiveShadow: false
      - id: explicit_true_obj
        mesh: box
        receiveShadow: true
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	objs := doc.Layers[0].Objects
	if len(objs) != 3 {
		t.Fatalf("got %d objects, want 3", len(objs))
	}
	if objs[0].ReceiveShadow != nil {
		t.Fatalf("default_obj: ReceiveShadow=%v, want nil", objs[0].ReceiveShadow)
	}
	if objs[1].ReceiveShadow == nil || *objs[1].ReceiveShadow {
		t.Fatalf("no_shadow_obj: ReceiveShadow=%v, want false", objs[1].ReceiveShadow)
	}
	if objs[2].ReceiveShadow == nil || !*objs[2].ReceiveShadow {
		t.Fatalf("explicit_true_obj: ReceiveShadow=%v, want true", objs[2].ReceiveShadow)
	}

	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	doc2, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("Decode round-trip: %v", err)
	}
	objs2 := doc2.Layers[0].Objects
	if objs2[0].ReceiveShadow != nil {
		t.Fatalf("round-trip default_obj ReceiveShadow = %v, want nil", objs2[0].ReceiveShadow)
	}
	if objs2[1].ReceiveShadow == nil || *objs2[1].ReceiveShadow {
		t.Fatalf("round-trip no_shadow_obj ReceiveShadow = %v, want false", objs2[1].ReceiveShadow)
	}
	if objs2[2].ReceiveShadow == nil || !*objs2[2].ReceiveShadow {
		t.Fatalf("round-trip explicit_true_obj ReceiveShadow = %v, want true", objs2[2].ReceiveShadow)
	}

	// Version < 4 must reject receiveShadow.
	v3 := `version: 3
name: LegacyV3
layers:
  - name: world
    objects:
      - id: obj
        receiveShadow: false
`
	if _, err := sceneformat.Parse([]byte(v3)); err == nil || !strings.Contains(err.Error(), "receiveShadow") {
		t.Fatalf("expected v3 receiveShadow error, got %v", err)
	}
}
