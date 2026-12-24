package sceneformat_test

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestSmartObjectComponentRoundTripAndExtract(t *testing.T) {
	raw := []byte(`# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v1.json
version: 1
name: Town
layers:
  - name: world
    objects:
      - id: town_bench
        name: Town Bench
        x: 100
        "y": 50
        components:
          smart_object:
            enabled: true
            slots:
              - id: left
                offset: [-12, 0]
                facing: 1.5
                tags:
                  - activity.rest.sit
                behavior: sit
                params:
                  comfort: 3
                  healRate: 1.5
              - id: right
                offset: [12, 0]
                facing: 1.5
                tags:
                  - activity.rest.sit
                behavior: sit
            tags:
              - activity.rest
            version: 1
      - id: parent_pivot
        x: 200
        "y": 100
        rotation: 1.5707964
        children:
          - id: nested_anvil
            x: 10
            components:
              smart_object:
                enabled: false
                slots:
                  - id: work
                    offset: [0, 8]
                    behavior: smith
                tags:
                  - activity.work
                version: 1
`)
	reg := sceneformat.SmartObjectComponentRegistry()
	doc, err := sceneformat.ParseWith(raw, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(encoded, raw) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, raw)
	}
	// Parsing without a ComponentRegistry still encodes identically.
	docNoReg, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse without registry: %v", err)
	}
	encodedNoReg, err := sceneformat.Encode(docNoReg)
	if err != nil {
		t.Fatalf("Encode without registry: %v", err)
	}
	if !bytes.Equal(encodedNoReg, raw) {
		t.Fatalf("no-registry round-trip mismatch:\ngot:\n%s\nwant:\n%s", encodedNoReg, raw)
	}

	objs, err := sceneformat.ExtractSmartObjects(doc)
	if err != nil {
		t.Fatalf("ExtractSmartObjects: %v", err)
	}
	if len(objs) != 2 {
		t.Fatalf("extracted %d smart objects, want 2", len(objs))
	}

	bench := objs[0]
	if bench.ID != "town_bench" || !bench.Enabled || len(bench.Slots) != 2 || bench.X != 100 || bench.Y != 50 {
		t.Fatalf("bench = %+v", bench)
	}
	if bench.Slots[0].Params["comfort"] != 3 {
		t.Fatalf("bench left params = %+v", bench.Slots[0].Params)
	}

	// PopulateSmartObjects preserves enabled=false on nested_anvil and composes parent rotation.
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	smartReg := ai.NewSmartObjects()
	if err := sceneformat.PopulateSmartObjects(built, smartReg); err != nil {
		t.Fatalf("PopulateSmartObjects: %v", err)
	}
	found := smartReg.FindInRadius(100, 50, 20, ai.SmartQuery{Tags: []string{"activity.rest"}})
	if len(found) != 2 {
		t.Fatalf("FindInRadius near bench = %v, want 2 slots", found)
	}
	// Disabled nested_anvil is registered but hidden until enabled.
	if got := smartReg.FindInRadius(200, 110, 50, ai.SmartQuery{Tags: []string{"activity.work"}}); len(got) != 0 {
		t.Fatalf("disabled nested_anvil returned %v", got)
	}
	smartReg.Enable("nested_anvil")
	wx, wy, _, ok := smartReg.SlotWorldPose("nested_anvil", "work")
	if !ok {
		t.Fatal("SlotWorldPose(nested_anvil, work) failed")
	}
	// Parent at (200, 100) rotated +pi/2: local child (10, 0) + slot (0, 8) = (10, 8) -> rotated (-8, 10) -> world (192, 110).
	if !(math.Abs(wx-192) <= 1e-3) || !(math.Abs(wy-110) <= 1e-3) {
		t.Fatalf("nested_anvil slot world pose = (%g, %g), want (192, 110)", wx, wy)
	}
}

func TestSmartObjectComponentValidationErrors(t *testing.T) {
	reg := sceneformat.SmartObjectComponentRegistry()
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "unknown slot field",
			yaml: `version: 1
layers:
  - name: world
    objects:
      - id: bench
        components:
          smart_object:
            version: 1
            slots:
              - id: left
                bogus: 123
`,
			want: `unknown field "bogus"`,
		},
		{
			name: "duplicate slot id",
			yaml: `version: 1
layers:
  - name: world
    objects:
      - id: bench
        components:
          smart_object:
            version: 1
            slots:
              - id: seat
              - id: seat
`,
			want: `duplicate slot id "seat"`,
		},
		{
			name: "empty slot id",
			yaml: `version: 1
layers:
  - name: world
    objects:
      - id: bench
        components:
          smart_object:
            version: 1
            slots:
              - behavior: sit
`,
			want: "non-empty id",
		},
		{
			name: "unsupported component version",
			yaml: `version: 1
layers:
  - name: world
    objects:
      - id: bench
        components:
          smart_object:
            version: 2
            slots: []
`,
			want: "above the maximum",
		},
		{
			name: "non-finite slot facing",
			yaml: `version: 1
layers:
  - name: world
    objects:
      - id: bench
        components:
          smart_object:
            version: 1
            slots:
              - id: left
                facing: .nan
`,
			want: "finite float",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{Components: reg})
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}
